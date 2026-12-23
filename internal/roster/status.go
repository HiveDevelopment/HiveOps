package roster

import (
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Player struct {
	Slot      int    `json:"slot"`
	Name      string `json:"name"`
	Score     int    `json:"score"`
	Ping      *int   `json:"ping"`
	Kills     *int   `json:"kills"`
	Deaths    *int   `json:"deaths"`
	ProfileID string `json:"profile_id,omitempty"`
	GUID      string `json:"-"`
	// Address is invalid for bots, loopback and rows without one. It is personal
	// data and never leaves this process through the roster.
	Address netip.Addr `json:"-"`
}

var statusRow = regexp.MustCompile(`^\s*(\d+)\s+(-?\d+)\s+(\d+|CNCT|ZMBI)\s+([a-zA-Z0-9_]{1,32})\s+(.*?)\s+\d+\s+([0-9.:\-]+|loopback|unknown)\s+-?\d+\s+\d+\s*$`)
var mapID = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func ParseStatus(text string) (string, []Player, error) {
	if len(text) > 64*1024 || !utf8.ValidString(text) {
		return "", nil, errors.New("invalid roster response")
	}
	rows := make([]Player, 0)
	seen := make(map[int]bool)
	guids := make(map[string]bool)
	header := false
	name := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "map:") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "map:"))
			if !mapID.MatchString(v) || name != "" {
				return "", nil, errors.New("invalid map header")
			}
			name = v
			continue
		}
		if strings.Join(strings.Fields(line), " ") == "num score ping guid name lastmsg address qport rate" {
			if header {
				return "", nil, errors.New("duplicate status header")
			}
			header = true
			continue
		}
		if line == "" || strings.Trim(line, "- ") == "" {
			continue
		}
		if !header {
			return "", nil, errors.New("unexpected status preamble")
		}
		m := statusRow.FindStringSubmatch(line)
		if m == nil {
			return "", nil, errors.New("incomplete or unsupported status row")
		}
		slot, e1 := strconv.Atoi(m[1])
		score, e2 := strconv.ParseInt(m[2], 10, 32)
		guid := strings.ToLower(m[4])
		if e1 != nil || e2 != nil || slot > 63 || seen[slot] || guids[guid] || len(rows) >= 64 {
			return "", nil, errors.New("invalid or duplicate player row")
		}
		seen[slot] = true
		guids[guid] = true
		var ping *int
		if n, e := strconv.Atoi(m[3]); e == nil {
			if n > 9999 {
				return "", nil, errors.New("invalid ping")
			}
			ping = &n
		}
		display := PlainText(m[5])
		if display == "" || strings.EqualFold(display, guid) {
			display = "Unnamed player"
		}
		if len(display) > 256 {
			return "", nil, errors.New("player name too long")
		}
		rows = append(rows, Player{Slot: slot, Name: display, Score: int(score), Ping: ping, GUID: guid})
	}
	if !header || name == "" {
		return "", nil, errors.New("status headers missing")
	}
	return name, rows, nil
}

// PlainText removes colour codes and control characters.
func PlainText(name string) string {
	runes := []rune(name)
	clean := make([]rune, 0, len(runes))
	for i, r := range runes {
		if i > 0 && r >= '0' && r <= '9' && runes[i-1] == '^' {
			continue
		}
		if r == '^' && i+1 < len(runes) && runes[i+1] >= '0' && runes[i+1] <= '9' {
			continue
		}
		if !unicode.IsControl(r) {
			clean = append(clean, r)
		}
	}
	return strings.TrimSpace(string(clean))
}

func address(text string) netip.Addr {
	host, _, _ := strings.Cut(text, ":")
	v, err := netip.ParseAddr(host)
	if err != nil || v.IsUnspecified() {
		return netip.Addr{}
	}
	return v
}

// Locate finds one identity for a moderation action. Unlike the public roster it
// tolerates other rows it cannot use, such as bots sharing an identifier, but it
// never guesses: an ambiguous target, or an absence that an unreadable row could
// explain, is an error.
func Locate(text, guid string) (slot int, connected bool, err error) {
	if len(text) > 64*1024 || !utf8.ValidString(text) {
		return 0, false, errors.New("invalid status response")
	}
	header, unreadable, found := false, false, 0
	slots := make(map[int]int)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !header {
			header = strings.Join(strings.Fields(line), " ") == "num score ping guid name lastmsg address qport rate"
			continue
		}
		if line == "" || strings.Trim(line, "- ") == "" {
			continue
		}
		m := statusRow.FindStringSubmatch(line)
		if m == nil {
			unreadable = true
			continue
		}
		n, e := strconv.Atoi(m[1])
		if e != nil || n > 63 {
			unreadable = true
			continue
		}
		slots[n]++
		if strings.EqualFold(m[4], guid) {
			found++
			slot, connected = n, m[3] != "ZMBI"
		}
	}
	switch {
	case !header:
		return 0, false, errors.New("status headers missing")
	case found > 1 || found == 1 && slots[slot] > 1:
		return 0, false, errors.New("ambiguous player row")
	case found == 0 && unreadable:
		return 0, false, errors.New("incomplete status response")
	}
	return slot, connected, nil
}

// Connected lists every readable row of a status response. Rows it cannot use, or
// that share a slot or identity, are left out rather than guessed at.
func Connected(text string) (string, []Player, error) {
	if len(text) > 64*1024 || !utf8.ValidString(text) {
		return "", nil, errors.New("invalid status response")
	}
	header, current := false, ""
	rows := []Player{}
	slots, guids := map[int]int{}, map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !header {
			if name, ok := strings.CutPrefix(line, "map:"); ok && mapID.MatchString(strings.TrimSpace(name)) {
				current = strings.TrimSpace(name)
			}
			header = strings.Join(strings.Fields(line), " ") == "num score ping guid name lastmsg address qport rate"
			continue
		}
		m := statusRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		slot, err := strconv.Atoi(m[1])
		if err != nil || slot > 63 {
			continue
		}
		v := Player{Slot: slot, Name: PlainText(m[5]), GUID: strings.ToLower(m[4]), Address: address(m[6])}
		slots[slot]++
		guids[v.GUID]++
		if m[3] == "ZMBI" {
			continue
		}
		if ping, err := strconv.Atoi(m[3]); err == nil {
			v.Ping = &ping
		}
		rows = append(rows, v)
	}
	if !header {
		return "", nil, errors.New("status headers missing")
	}
	kept := rows[:0]
	for _, v := range rows {
		if slots[v.Slot] == 1 && guids[v.GUID] == 1 {
			kept = append(kept, v)
		}
	}
	return current, kept, nil
}
