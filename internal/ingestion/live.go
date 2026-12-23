package ingestion

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// liveWindow bounds how old an unread line may be and still count as live. Polls
// run every second, so a longer silence means lines were waiting, not just typed.
const liveWindow = 15 * time.Second

// Line is one record that was appended while its log was being followed.
type Line struct {
	EventID, ServerID string
	Kind              string // chat, join, quit, kill, match, or script
	GUID, Name        string
	Slot              int
	Victim            string // GUID; a kill's GUID and Name are the attacker's
	Message           string // for script, everything after its prefix
	Team              bool
	ObservedAt        int64
}

// Listener receives lines after their batch is durably committed. Calls come from
// the log reader and must return quickly. Gap means lines were or may have been
// missed, so anything inferred from an unbroken stream no longer holds.
type Listener interface {
	Live(Line)
	Gap(serverID string)
}

// Listeners passes everything to each of several listeners in order.
type Listeners []Listener

func (l Listeners) Live(line Line) {
	for _, v := range l {
		v.Live(line)
	}
}
func (l Listeners) Gap(server string) {
	for _, v := range l {
		v.Gap(server)
	}
}

// The layout is the inspected IW4MAdmin say pattern. Team chat is recognised here
// for commands only; its stored event stays unparsed, so it never becomes public.
var chatPattern = regexp.MustCompile(`^(?:\d+:\d{2} )(say|sayteam);(-?[A-Fa-f0-9_]{1,32}|bot[0-9]+|0);([0-9]{1,3});([^;]*);(.*)$`)

func liveLine(raw []byte, record Record) (Line, bool) {
	switch record.Kind {
	case "PlayerConnected", "PlayerDisconnected":
		slot, err := strconv.Atoi(record.Fields["slot"])
		if err != nil {
			return Line{}, false
		}
		kind := map[string]string{"PlayerConnected": "join", "PlayerDisconnected": "quit"}[record.Kind]
		return Line{Kind: kind, GUID: record.Fields["guid"], Name: record.Fields["name"], Slot: slot}, true
	case "PlayerKill":
		return Line{Kind: "kill", GUID: record.Fields["attacker_guid"], Name: record.Fields["attacker_name"], Victim: record.Fields["victim_guid"], Slot: -1}, true
	case "MatchStarted":
		return Line{Kind: "match", Slot: -1}, true
	case "ScriptReport":
		_, report, _ := strings.Cut(strings.TrimSpace(string(raw)), scriptPrefix)
		return Line{Kind: "script", Slot: -1, Message: report}, true
	case "ChatMessage", "Unparsed":
		m := chatPattern.FindStringSubmatch(strings.TrimSpace(strings.ToValidUTF8(string(raw), "")))
		if m == nil {
			return Line{}, false
		}
		slot, err := strconv.Atoi(m[3])
		if err != nil {
			return Line{}, false
		}
		// The game may put a control byte in front of the message.
		message := strings.TrimSpace(strings.TrimLeftFunc(m[5], unicode.IsControl))
		return Line{Kind: "chat", GUID: m[2], Name: m[4], Slot: slot, Message: message, Team: m[1] == "sayteam"}, true
	}
	return Line{}, false
}

// follow decides, for one committed batch, whether its lines were live. Lines are
// live only when the reader had already reached the end of this same file shortly
// before, so history, restarts, rotation and recovery never look like new chat.
func (t *Tailer) follow(report Report, atEnd bool) {
	if t.listener == nil {
		return
	}
	now := time.Now()
	if t.live && now.Sub(t.tailAt) >= liveWindow {
		t.unfollow()
	}
	if t.live {
		for _, line := range report.lines {
			t.listener.Live(line)
		}
	}
	if atEnd {
		t.live, t.tailAt = true, now
	}
}

func (t *Tailer) unfollow() {
	if t.listener != nil && t.live {
		t.live = false
		t.listener.Gap(t.serverID)
	}
}
