package chat

import (
	"context"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/lang"
)

func TestTagPictureAndConsoleCommands(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	f.expect(2, "!act VIP", "refused", "needs the Owner rank")
	f.expect(1, "!act VIP", "done", "Tag created")
	f.expect(1, "!sct alice vip", "done", "Alice")
	f.expect(1, "!sct alice nothing", "refused", "tellraw 1")
	if tags, err := f.store.PlayerTags(ctx, id("c3")); err != nil || len(tags) != 1 || tags[0].Name != "VIP" {
		t.Fatal(tags, err)
	}
	f.expect(1, "!lct", "done", "VIP")
	f.expect(1, "!usct alice", "done", "Alice")
	f.expect(1, "!rct VIP", "done", "Tag deleted")

	pictures := false
	f.Pictures(func() bool { return pictures })
	f.expect(3, "!sg alice@example.test", "refused", "Profile pictures are turned off")
	pictures = true
	f.expect(3, "!sg alice@example.test", "done", "tellraw 3")
	if hash, err := f.store.Picture(ctx, id("c3")); err != nil || len(hash) != 64 {
		t.Fatal(hash, err)
	}
	f.expect(3, "!sg off", "done", "tellraw 3")
	if hash, _ := f.store.Picture(ctx, id("c3")); hash != "" {
		t.Fatal(hash)
	}

	f.expect(2, "!rcon fast_restart", "refused", "needs the Owner rank")
	f.expect(1, "!rcon set g_password topsecret", "done", "set g_password topsecret")
	f.expect(1, "!rcon rcon_password", "refused", "only changed in the server's RCON settings")
	f.expect(1, "!rcon status; quit", "refused", "without semicolons")
	var n int
	if err := f.store.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM chat_commands WHERE arguments LIKE '%topsecret%' OR detail LIKE '%topsecret%' OR arguments LIKE '%example.test%')+(SELECT COUNT(*) FROM rcon_commands WHERE detail LIKE '%topsecret%')`).Scan(&n); err != nil || n != 0 {
		t.Fatal("private text was recorded", n, err)
	}
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action LIKE '%rcon%'`).Scan(&n); err != nil || n == 0 {
		t.Fatal("console command was not audited", err)
	}
}

func TestPlayersReadTheChosenLanguage(t *testing.T) {
	f := setup(t, false)
	defer lang.SetGame("en")
	_, english := f.says(3, "!ping")
	lang.SetGame("de")
	_, german := f.says(3, "!ping")
	if english == "" || german == "" || english == german {
		t.Fatal(english, german)
	}
}
