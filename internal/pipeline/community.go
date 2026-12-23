package pipeline

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"unicode"
)

func publicText(s string, limit int) string {
	runes := []rune(s)
	result := make([]rune, 0, min(len(runes), limit))
	for i := 0; i < len(runes) && len(result) < limit; i++ {
		r := runes[i]
		if r == '^' && i+1 < len(runes) && runes[i+1] >= '0' && runes[i+1] <= '9' {
			i++
			continue
		}
		if !unicode.IsControl(r) {
			result = append(result, r)
		}
	}
	return strings.TrimSpace(string(result))
}

// PublicChat cleans a message as it is shown, and leaves out typed commands.
func PublicChat(text string) (string, bool) {
	text = publicText(text, 512)
	return text, text != "" && !strings.ContainsAny(text[:1], "!/@")
}
func (p *Processor) community(ctx context.Context, tx *sql.Tx, event pending, fields map[string]string) error {
	kind := map[string]string{"PlayerConnected": "joined", "PlayerDisconnected": "left", "ChatMessage": "chat"}[event.kind]
	if kind == "" {
		return nil
	}
	guid := fields["guid"]
	if guid == "" || len(guid) > 128 {
		return nil
	}
	name := publicText(fields["name"], 255)
	if name == "" || name == guid {
		name = "Unnamed player"
	}
	message := ""
	if kind == "chat" {
		var ok bool
		if message, ok = PublicChat(fields["message"]); !ok || p.hidden != nil && p.hidden(message) {
			return nil
		}
	}
	hash := sha256.Sum256([]byte(event.game + "\x00" + guid))
	id := hex.EncodeToString(hash[:])
	_, err := tx.ExecContext(ctx, p.store.Bind(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,?,?,?,?,?)`), event.id, event.server, kind, id, name, message, event.observed)
	return err
}
