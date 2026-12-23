package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// ImportedName is the event kind of a name taken over from IW4MAdmin.
const ImportedName = "ImportedPlayerName"

// Fields are HiveOps's already parsed event fields, shared by live processing
// and historical attribution. A GUID is observed once per source event.
func Observations(kind string, fields map[string]string) map[string]string {
	values := make(map[string]string, 2)
	switch kind {
	case "PlayerConnected", "PlayerDisconnected", "PlayerTeamChanged", "ChatMessage", "ScriptReport", ImportedName:
		values[fields["guid"]] = fields["name"]
	case "PlayerKill":
		values[fields["victim_guid"]] = fields["victim_name"]
		values[fields["attacker_guid"]] = fields["attacker_name"]
	}
	for guid := range values {
		if guid == "" || len(guid) > 128 {
			delete(values, guid)
		}
	}
	return values
}
func ID(game, guid string) string {
	sum := sha256.Sum256([]byte(game + "\x00" + guid))
	return hex.EncodeToString(sum[:])
}
func Name(name, guid string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	runes := []rune(name)
	name = string(runes[:min(len(runes), 255)])
	if name == "" {
		return guid
	}
	return name
}
func Classification(guid string) string {
	if strings.HasPrefix(guid, "bot") {
		return "bot-prefix"
	}
	return "unverified"
}
