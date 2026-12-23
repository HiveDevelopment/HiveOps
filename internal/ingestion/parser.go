package ingestion

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Record struct {
	Kind        string            `json:"kind"`
	Raw         []byte            `json:"raw_base64"`
	GameSeconds *int64            `json:"game_seconds,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
}

const scriptPrefix = "HIVEOPS;"

// Parse recognizes only layouts verified in the local ARN Stats and Bot Warfare
// sources. It does not infer wall-clock timestamps, teams, wins or ratings.
func Parse(raw []byte) Record {
	r := Record{Kind: "Unparsed", Raw: raw}
	if !utf8.Valid(raw) {
		return r
	}
	body := strings.TrimSpace(string(bytes.TrimSuffix(raw, []byte{'\r'})))
	if stamp, rest, ok := strings.Cut(body, " "); ok {
		if mm, ss, ok := strings.Cut(stamp, ":"); ok {
			m, e1 := strconv.ParseInt(mm, 10, 32)
			s, e2 := strconv.ParseInt(ss, 10, 32)
			if e1 == nil && e2 == nil && m >= 0 && s >= 0 && s < 60 {
				seconds := m*60 + s
				r.GameSeconds = &seconds
				body = strings.TrimSpace(rest)
			}
		}
	}
	if strings.HasPrefix(body, "BWDIAG|") {
		p := strings.SplitN(body, "|", 5)
		if len(p) == 5 {
			if _, e := strconv.ParseUint(p[1], 10, 64); e == nil {
				if _, e = strconv.ParseUint(p[2], 10, 64); e == nil {
					r.Kind = "BotDiagnosticReceived"
					r.Fields = map[string]string{"sequence": p[1], "game_ms": p[2], "category": p[3], "details": p[4]}
				}
			}
		}
		return r
	}
	for _, prefix := range []string{"BWPERF|", "BWCOMBAT|", "BWPERSONALITY|", "BWNAV|"} {
		if strings.HasPrefix(body, prefix) {
			p := strings.SplitN(body, "|", 3)
			if len(p) == 3 {
				r.Kind = "BotDiagnosticReceived"
				r.Fields = map[string]string{"format": strings.TrimSuffix(prefix, "|"), "category": p[1], "details": p[2]}
			}
			return r
		}
	}
	if r.GameSeconds == nil {
		return r
	}
	switch {
	case strings.HasPrefix(body, scriptPrefix):
		// Written by game/iw4x/.../hiveops.gsc. The raw line holds everything.
		r.Kind = "ScriptReport"
		if p := strings.SplitN(body, ";", 6); len(p) == 6 && p[1] == "S" && p[2] == "1" && p[3] == "N" {
			r.Fields = map[string]string{"guid": p[4], "name": p[5]}
		}
	// IW4x r5510 dedicated servers write the bare word, without settings or map.
	case body == "InitGame", strings.HasPrefix(body, "InitGame:"):
		r.Kind = "MatchStarted"
		parts := strings.Split(strings.TrimSpace(strings.TrimPrefix(body, "InitGame:")), "\\")
		for i := 1; i+1 < len(parts); i += 2 {
			if parts[i] == "mapname" {
				r.Fields = map[string]string{"map": parts[i+1]}
				break
			}
		}
	case strings.HasPrefix(body, "ExitLevel:"):
		r.Kind = "MatchEnded"
	case strings.HasPrefix(body, "ShutdownGame:"):
		r.Kind = "GameShutdown"
	default:
		if strings.HasPrefix(body, "say;") {
			p := strings.SplitN(body, ";", 5)
			if len(p) == 5 && len(p[1]) > 0 && len(p[1]) <= 128 {
				if _, err := strconv.ParseUint(p[2], 10, 16); err == nil {
					r.Kind = "ChatMessage"
					r.Fields = map[string]string{"guid": p[1], "slot": p[2], "name": p[3], "message": p[4]}
				}
			}
			return r
		}
		p := strings.Split(body, ";")
		switch p[0] {
		case "J", "Q":
			if len(p) >= 4 {
				r.Kind = map[string]string{"J": "PlayerConnected", "Q": "PlayerDisconnected"}[p[0]]
				r.Fields = map[string]string{"guid": p[1], "slot": p[2], "name": strings.Join(p[3:], ";")}
			}
		case "JT":
			if len(p) >= 5 {
				r.Kind = "PlayerTeamChanged"
				r.Fields = map[string]string{"guid": p[1], "slot": p[2], "team": p[3], "name": strings.Join(p[4:], ";")}
			}
		case "K":
			if len(p) >= 13 {
				r.Kind = "PlayerKill"
				r.Fields = map[string]string{"victim_guid": p[1], "victim_team": p[3], "victim_name": p[4], "attacker_guid": p[5], "attacker_team": p[7], "attacker_name": p[8], "weapon": p[9], "damage": p[10], "means_of_death": p[11], "hit_location": p[12]}
			}
		}
	}
	return r
}
func (r Record) JSON() string { b, _ := json.Marshal(r); return string(b) }
