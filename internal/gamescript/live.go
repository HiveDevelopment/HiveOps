package gamescript

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// The live match view reads what the script writes with hiveops_live 1: eight
// small files used in turn, one second of the match in each. HiveOps only reads
// them, keeps the last minutes in memory and never stores a position.
const (
	liveFiles    = 8
	liveFileSize = 128 << 10
	liveStale    = 10 * time.Second
	liveAtOnce   = 12 // seconds handed out in one answer
	liveBehind   = 5  // seconds a new viewer starts behind, so playing never stops

	// LiveDelay is the usual head start of the match over public viewers, so that
	// nobody can use the page to find their opponents.
	LiveDelay    = 60
	liveDelayMin = 15
	liveDelayMax = 300
)

// LiveServer is what an owner chose for one server's public live match.
type LiveServer struct {
	Public bool `json:"public"`
	Delay  int  `json:"delay"` // seconds
}

type LivePlayer struct {
	Slot     int    `json:"slot"`
	PlayerID string `json:"player_id,omitempty"`
	Name     string `json:"name"`
	Team     string `json:"team"`
	Kills    int    `json:"kills"`
	Deaths   int    `json:"deaths"`
	Score    int    `json:"score"`
	Weapon   string `json:"weapon"`
}

// LiveFrame is one moment. Each player is slot, x, y, z, yaw, pitch and flags:
// 1 crouching, 2 lying, 4 looking through the sight, 8 fired since the last one.
type LiveFrame struct {
	Time    int      `json:"time"`
	Players [][7]int `json:"players"`
}

type LiveKill struct {
	Time     int    `json:"time"`
	Attacker int    `json:"attacker"` // -1 for the world
	Victim   int    `json:"victim"`
	Weapon   string `json:"weapon"`
	Headshot bool   `json:"headshot"`
}

// LiveSecond is one file of the script.
type LiveSecond struct {
	ID        int64        `json:"id"` // rises by one, whatever the script counts
	Match     string       `json:"match"`
	Map       string       `json:"map"`
	GameType  string       `json:"game_type"`
	TeamBased bool         `json:"team_based"`
	Time      int          `json:"time"`
	Allies    int          `json:"allies"`
	Axis      int          `json:"axis"`
	Left      int          `json:"left"` // milliseconds, or -1 without a limit
	Players   []LivePlayer `json:"players"`
	Frames    []LiveFrame  `json:"frames"`
	Kills     []LiveKill   `json:"kills"`

	number  int
	arrived time.Time
}

// Live is an answer to a viewer. State is waiting, live, stale or error.
type Live struct {
	Name    string       `json:"name,omitempty"` // of the server, for the public page
	State   string       `json:"state"`
	Detail  string       `json:"detail"`
	Delay   int          `json:"delay"`
	Seconds []LiveSecond `json:"seconds"`
}

type liveSeen struct {
	changed time.Time
	size    int64
}

type live struct {
	folder  string
	started bool // whether what was there at the start has been passed over
	seen    [liveFiles]liveSeen
	next    int64
	seconds []LiveSecond
	problem string
}

// liveFolders finds where the script of each server writes: beside the folder of
// the game log, or where its statistics file already is.
func liveFolders(sources []config.LogSource) map[string]string {
	result := map[string]string{}
	for _, v := range sources {
		if v.Path == "" {
			continue // a log on another computer
		}
		if v.Stats {
			result[v.ServerID] = filepath.Dir(v.Path)
		} else if result[v.ServerID] == "" {
			result[v.ServerID] = filepath.Join(filepath.Dir(filepath.Dir(v.Path)), "scriptdata", "hiveops")
		}
	}
	return result
}

// FollowLive names the game logs, whose folders tell where the live files are.
// It must be called before Run.
func (s *Service) FollowLive(sources []config.LogSource) {
	for id, folder := range liveFolders(sources) {
		s.live[id] = &live{folder: folder}
	}
}

func (s *Service) runLive(ctx context.Context) {
	ticker := time.NewTicker(s.liveEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for id := range s.live {
				if s.Enabled(id) {
					s.readLive(ctx, id)
				}
			}
		}
	}
}

func (s *Service) readLive(ctx context.Context, server string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, err := s.store.Server(ctx, server)
	if err != nil {
		return
	}
	// Only this goroutine changes these fields; viewers read seconds and problem.
	l, fresh, found := s.live[server], []LiveSecond{}, false
	for i := range liveFiles {
		path := filepath.Join(l.folder, "live_"+strconv.Itoa(v.Port)+"_"+strconv.Itoa(i)+".txt")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > liveFileSize {
			continue
		}
		found = true
		if now := (liveSeen{info.ModTime(), info.Size()}); now != l.seen[i] {
			second, ok := parseLive(readSmall(path))
			if !l.started {
				l.seen[i] = now // from before HiveOps started, so its age is unknown
			} else if ok {
				l.seen[i] = now
				fresh = append(fresh, second)
			}
			// Half a file stays unseen and is read again next time.
		}
	}
	l.started = true
	slices.SortFunc(fresh, func(a, b LiveSecond) int { return a.number - b.number })
	s.mu.Lock()
	defer s.mu.Unlock()
	l.problem = ""
	if !found {
		l.problem = "The game script writes no live match files for this server yet."
	}
	now := time.Now()
	for i, second := range fresh {
		// A file that was late. A much lower number means the count began again.
		if n := len(l.seconds); n > 0 && second.number <= l.seconds[n-1].number && second.number > l.seconds[n-1].number-2*liveFiles {
			continue
		}
		l.next++
		// Several files at once are seconds that were waiting, so they are spread.
		second.ID, second.arrived = l.next, now.Add(-time.Duration(len(fresh)-1-i)*time.Second)
		if s.store.BotsHidden() {
			second.withoutBots()
		}
		l.seconds = append(l.seconds, second)
	}
	drop := 0
	for drop < len(l.seconds) && now.Sub(l.seconds[drop].arrived) > (liveDelayMax+30)*time.Second {
		drop++
	}
	l.seconds = slices.Delete(l.seconds, 0, drop)
}

// withoutBots leaves bots out everywhere, or nameless figures would remain.
func (v *LiveSecond) withoutBots() {
	bots := map[int]bool{}
	v.Players = slices.DeleteFunc(v.Players, func(p LivePlayer) bool {
		if p.PlayerID == "" {
			bots[p.Slot] = true
		}
		return p.PlayerID == ""
	})
	for i := range v.Frames {
		v.Frames[i].Players = slices.DeleteFunc(v.Frames[i].Players, func(p [7]int) bool { return bots[p[0]] })
	}
	v.Kills = slices.DeleteFunc(v.Kills, func(k LiveKill) bool { return bots[k.Attacker] || bots[k.Victim] })
}

func readSmall(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, liveFileSize))
	return string(b)
}

// LiveHealth tells the owner when the last part of a match arrived.
type LiveHealth struct {
	ReadAt int64  `json:"read_at"`
	Detail string `json:"detail"`
}

func (l *live) health() LiveHealth {
	v := LiveHealth{Detail: l.problem}
	if n := len(l.seconds); n > 0 {
		v.ReadAt = l.seconds[n-1].arrived.UnixMilli()
	}
	return v
}

// PublicLive reports whether an owner opened a server's live match to everybody.
func (s *Service) PublicLive(server string) bool {
	c := s.current.Load()
	return c.servers[server].Enabled && c.Live[server].Public
}

// LiveMatch returns the seconds after the one a viewer had last. Public viewers
// get them only after the delay the owner chose.
func (s *Service) LiveMatch(server string, after int64, public bool) Live {
	result := Live{State: "error", Seconds: []LiveSecond{}}
	if !s.Enabled(server) {
		result.Detail = "The game script is not turned on for this server."
		return result
	}
	if public {
		result.Delay = s.current.Load().Live[server].Delay
	}
	l := s.live[server]
	if l == nil {
		result.Detail = "HiveOps does not read this server's game log from a local file, so it cannot find the live match files."
		return result
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	ready := []LiveSecond{}
	for _, v := range l.seconds {
		if now.Sub(v.arrived) >= time.Duration(result.Delay)*time.Second {
			ready = append(ready, v)
		}
	}
	if len(ready) == 0 {
		result.State, result.Detail = "waiting", "Waiting for the first part of the match."
		if len(l.seconds) == 0 && l.problem != "" {
			result.Detail = l.problem
		}
		return result
	}
	last := ready[len(ready)-1]
	result.State = "live"
	if now.Sub(last.arrived) > time.Duration(result.Delay)*time.Second+liveStale {
		result.State = "stale"
	}
	// A viewer who was away too long, or from before a restart, starts anew.
	from := max(0, len(ready)-liveBehind)
	if after > 0 && after <= last.ID && last.ID-after <= liveAtOnce {
		from = len(ready) - int(last.ID-after)
	}
	result.Seconds = append(result.Seconds, ready[max(0, from):]...)
	return result
}

// parseLive reads one file of the script. Everything in it comes from the game,
// so a second with anything unexpected is refused as a whole.
func parseLive(text string) (LiveSecond, bool) {
	v := LiveSecond{Players: []LivePlayer{}, Frames: []LiveFrame{}, Kills: []LiveKill{}}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	head, end := strings.Split(lines[0], ";"), lines[len(lines)-1]
	if len(lines) < 3 || len(head) != 7 || head[0] != "L" || head[1] != "1" || end != "E;"+head[2] || len(lines) > 512 {
		return v, false
	}
	numbers, ok := numbersOf(head[2:3])
	mapName, gameType := strings.ToLower(head[4]), strings.ToLower(head[5])
	if !ok || !nameText.MatchString(head[3]) || !nameText.MatchString(mapName) || !nameText.MatchString(gameType) {
		return v, false
	}
	v.number, v.Match, v.Map, v.GameType, v.TeamBased = numbers[0], head[3], mapName, gameType, head[6] == "1"
	slots := map[int]bool{}
	for _, line := range lines[1 : len(lines)-1] {
		kind, rest, _ := strings.Cut(line, ";")
		switch kind {
		case "T":
			n, ok := numbersOf(strings.Split(rest, ";"))
			if !ok || len(n) != 4 {
				return v, false
			}
			v.Time, v.Allies, v.Axis, v.Left = n[0], n[1], n[2], max(-1, n[3])
		case "P":
			p := strings.SplitN(rest, ";", 8)
			if len(p) != 8 {
				return v, false
			}
			n, ok := numbersOf([]string{p[0], p[3], p[4], p[5]})
			if !ok || n[0] < 0 || n[0] > 63 || slots[n[0]] || !guidText.MatchString(p[1]) {
				return v, false
			}
			slots[n[0]] = true
			player := LivePlayer{Slot: n[0], Name: identity.Name(p[7], "Slot "+p[0]), Team: "none", Kills: n[1], Deaths: n[2], Score: n[3]}
			if p[2] == "allies" || p[2] == "axis" || p[2] == "spectator" {
				player.Team = p[2]
			}
			if database.RealIdentity(p[1]) {
				player.PlayerID = identity.ID("iw4x", p[1])
			}
			player.Weapon = weaponText(p[6])
			v.Players = append(v.Players, player)
		case "S":
			parts := strings.Split(rest, "/")
			at, ok := numbersOf(parts[:1])
			if !ok || len(parts) > 65 || len(v.Frames) >= 20 {
				return v, false
			}
			frame := LiveFrame{Time: at[0], Players: [][7]int{}}
			for _, part := range parts[1:] {
				n, ok := numbersOf(strings.Split(part, ","))
				if !ok || len(n) != 7 || n[0] < 0 || n[0] > 63 {
					return v, false
				}
				frame.Players = append(frame.Players, [7]int(n))
			}
			v.Frames = append(v.Frames, frame)
		case "K":
			p := strings.Split(rest, ";")
			if len(p) != 6 || len(v.Kills) >= 64 {
				return v, false
			}
			n, ok := numbersOf(p[:3])
			if !ok || n[1] < -1 || n[1] > 63 || n[2] < 0 || n[2] > 63 {
				return v, false
			}
			v.Kills = append(v.Kills, LiveKill{Time: n[0], Attacker: n[1], Victim: n[2], Weapon: weaponText(p[3]), Headshot: p[4] == "MOD_HEAD_SHOT"})
		default:
			return v, false
		}
	}
	return v, len(v.Frames) > 0
}

func weaponText(text string) string {
	if text = strings.ToLower(text); nameText.MatchString(text) && text != "none" {
		return text
	}
	return ""
}

func numbersOf(texts []string) ([]int, bool) {
	result := make([]int, len(texts))
	for i, text := range texts {
		n, err := strconv.Atoi(text)
		if err != nil || n < -1<<31 || n > 1<<31-1 {
			return nil, false
		}
		result[i] = n
	}
	return result, true
}
