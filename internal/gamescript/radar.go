package gamescript

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

const (
	watchFor  = 10 * time.Second // reading stops this long after the last viewer
	publish   = 30               // seconds the script keeps publishing without a reminder
	staleFrom = 10 * time.Second
	maxParts  = 4
)

type RadarPlayer struct {
	Slot     int    `json:"slot"`
	PlayerID string `json:"player_id"`
	Name     string `json:"name"`
	Bot      bool   `json:"bot,omitempty"`
	Team     string `json:"team"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Yaw      int    `json:"yaw"`
	Alive    bool   `json:"alive"`
	Kills    int    `json:"kills"`
	Deaths   int    `json:"deaths"`
	Score    int    `json:"score"`
	Weapon   string `json:"weapon"`
	guid     string
}

// Radar is the newest picture of one server. State is waiting, live, stale or error.
type Radar struct {
	State     string        `json:"state"`
	Detail    string        `json:"detail"`
	Map       string        `json:"map"`
	Area      *Area         `json:"area"`
	UpdatedAt int64         `json:"updated_at"`
	Players   []RadarPlayer `json:"players"`
}

type radar struct {
	viewed, next, reminded, changed time.Time
	busy                            bool
	clock                           string // the game time of the last picture
	picture                         Radar
}

// Radar returns the newest picture and keeps the server being read for a moment.
func (s *Service) Radar(server string) Radar {
	switch {
	case !s.Enabled(server):
		return Radar{State: "error", Detail: "The game script is not turned on for this server.", Players: []RadarPlayer{}}
	case s.shadow:
		return Radar{State: "error", Detail: "Shadow mode is on, so HiveOps does not ask the game server for positions.", Players: []RadarPlayer{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.radars[server]
	if r == nil {
		r = &radar{picture: Radar{State: "waiting", Players: []RadarPlayer{}}}
		s.radars[server] = r
	}
	r.viewed = time.Now()
	v := r.picture
	if v.State == "live" && time.Since(r.changed) > staleFrom {
		v.State = "stale"
	}
	return v
}

func (s *Service) pollRadars(ctx context.Context, now time.Time) {
	s.mu.Lock()
	ready := []string{}
	for id, r := range s.radars {
		if now.Sub(r.viewed) > watchFor && !r.busy {
			delete(s.radars, id) // positions are never kept
		} else if !r.busy && !now.Before(r.next) {
			r.busy = true
			ready = append(ready, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ready {
		s.readRadar(ctx, id)
	}
}

// readRadar has the lowest priority, so bans and commands always go first.
func (s *Service) readRadar(ctx context.Context, server string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var players []RadarPlayer
	var mapName, clock string
	remind := false
	s.mu.Lock()
	if r := s.radars[server]; r != nil {
		remind = time.Since(r.reminded) > publish/2*time.Second
	}
	s.mu.Unlock()
	finish := func(outcome rcon.Outcome) {
		s.mu.Lock()
		defer s.mu.Unlock()
		r := s.radars[server]
		if r == nil {
			return
		}
		r.busy, r.next = false, time.Now().Add(s.radarEvery)
		switch outcome.State {
		case "done":
			if remind {
				r.reminded = time.Now()
			}
			if clock != r.clock {
				r.clock, r.changed = clock, time.Now()
				r.picture = Radar{State: "live", Map: mapName, Area: areas[mapName], UpdatedAt: time.Now().UnixMilli(), Players: players}
			}
		case "waiting":
			// A new map forgets the reminder, so a wait without one needs it again.
			r.reminded = time.Time{}
			if remind {
				r.reminded = time.Now()
			}
			r.picture = Radar{State: "waiting", Detail: outcome.Detail, Players: []RadarPlayer{}}
		default:
			r.reminded = time.Time{}
			if r.picture.State == "live" && time.Since(r.changed) < staleFrom {
				return // one lost answer is no reason to empty the page
			}
			detail := outcome.Detail
			if detail == "" {
				detail = "The server could not be asked over RCON."
			}
			r.picture = Radar{State: "error", Detail: detail, Players: []RadarPlayer{}}
		}
	}
	err := s.engine.Open(ctx, rcon.Session{
		ServerID: server, ActorID: database.SystemActor, Action: "script", Priority: 20, Unrecorded: true,
		Permitted: func(context.Context) bool { return s.Enabled(server) },
		Run: func(ctx context.Context, console *rcon.Console) rcon.Outcome {
			if remind {
				if err := console.WatchRadar(publish); err != nil {
					return rcon.Outcome{State: "failed", Detail: "The server did not answer."}
				}
			}
			for part, parts := 0, 1; part < parts; part++ {
				text, err := console.Dvar("hiveops_radar_" + strconv.Itoa(part))
				if err != nil {
					return rcon.Outcome{State: "failed", Detail: "The game script did not answer. Check that it is installed and that a map has started since."}
				}
				if text == "" && part == 0 {
					return rcon.Outcome{State: "waiting", Detail: "Waiting for the game script to send positions."}
				}
				count, name, at, list, ok := parseRadar(text)
				if !ok {
					return rcon.Outcome{State: "failed", Detail: "The game script sent positions that HiveOps could not read."}
				}
				if part == 0 {
					parts, mapName, clock = min(count, maxParts), name, at
				} else if name != mapName {
					break // the map changed between two reads
				}
				players = append(players, list...)
			}
			var err error
			if players, err = s.named(ctx, server, players); err != nil {
				return rcon.Outcome{State: "failed", Detail: "Player names could not be read."}
			}
			return rcon.Outcome{State: "done"}
		},
		Done: finish,
	})
	if err != nil {
		finish(rcon.Outcome{State: "failed", Detail: "Nothing was sent: " + err.Error()})
	}
}

// parseRadar reads "parts|map|game time/slot,guid,team,x,y,yaw,alive,kills,
// deaths,score,weapon/...". One unreadable entry refuses the whole text.
func parseRadar(text string) (parts int, name, clock string, players []RadarPlayer, ok bool) {
	entries := strings.Split(text, "/")
	head := strings.Split(entries[0], "|")
	if len(head) != 3 || !nameText.MatchString(head[1]) {
		return
	}
	parts, err := strconv.Atoi(head[0])
	if err != nil || parts < 1 || parts > 16 {
		return
	}
	if _, err = strconv.ParseInt(head[2], 10, 64); err != nil {
		return
	}
	players = []RadarPlayer{}
	for _, entry := range entries[1:] {
		p := strings.Split(entry, ",")
		if len(p) != 11 || !guidText.MatchString(p[1]) || len(players) >= 64 {
			return
		}
		n := map[int]int{}
		for _, i := range []int{0, 3, 4, 5, 6, 7, 8, 9} {
			if n[i], err = strconv.Atoi(p[i]); err != nil || n[i] < -1<<24 || n[i] > 1<<24 {
				return
			}
		}
		if n[0] < 0 || n[0] > 63 {
			return
		}
		v := RadarPlayer{Slot: n[0], guid: p[1], Team: "none", X: n[3], Y: n[4], Yaw: n[5], Alive: n[6] == 1, Kills: n[7], Deaths: n[8], Score: n[9]}
		if p[2] == "allies" || p[2] == "axis" || p[2] == "spectator" {
			v.Team = p[2]
		}
		if weapon := strings.ToLower(p[10]); nameText.MatchString(weapon) && weapon != "none" {
			v.Weapon = weapon
		}
		players = append(players, v)
	}
	return parts, head[1], head[2], players, true
}

// named adds the names HiveOps knows from the log, which the script does not send.
func (s *Service) named(ctx context.Context, server string, players []RadarPlayer) ([]RadarPlayer, error) {
	open, err := s.store.OpenConnections(ctx, server)
	if err != nil {
		return nil, err
	}
	result, seen := []RadarPlayer{}, map[int]bool{}
	for _, p := range players {
		if seen[p.Slot] {
			continue
		}
		seen[p.Slot], p.Bot = true, !database.RealIdentity(p.guid)
		if v, ok := open[strings.ToLower(p.guid)]; ok {
			p.PlayerID, p.Name = v.PlayerID, v.Name
		} else {
			p.Name = "Slot " + strconv.Itoa(p.Slot)
		}
		result = append(result, p)
	}
	return result, nil
}
