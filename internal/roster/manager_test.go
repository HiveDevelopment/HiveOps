package roster

import (
	"context"
	"encoding/json"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

func TestShadowRosterUsesAuthorizedStatusOnly(t *testing.T) {
	ctx := context.Background()
	s, err := database.Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if _, err = s.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES ('owner','owner','unused','owner',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('s','Fixture','127.0.0.1',?,'iw4x',1)`, socket.LocalAddr().(*net.UDPAddr).Port); err != nil {
		t.Fatal(err)
	}
	e, err := rcon.New(ctx, s, config.Config{Shadow: true, CredentialKey: make([]byte, 32)}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err = e.Configure(ctx, "s", "owner", rcon.ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, RosterPolling: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Source(ctx, "source", "s"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`INSERT INTO log_streams(id,server_id,source_id,file_identity,generation) VALUES ('live','s','source','fixture',1)`, `INSERT INTO current_matches(server_id,match_id,map_name,source_id,active) VALUES ('s','match','mp_rust','source',1)`, `INSERT INTO match_counts(server_id,guid,kills,deaths) VALUES ('s','abc12345',7,3)`} {
		if _, err = s.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	received := make(chan string, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 8192)
		socket.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, peer, err := socket.ReadFrom(buf)
		if err != nil {
			return
		}
		received <- string(buf[:n])
		socket.WriteTo([]byte("\xff\xff\xff\xffprint\n"+fixtureStatus), peer)
	}()
	healthy := true
	m := New(s, e, func(string) bool { return healthy })
	m.collect(ctx, database.RosterSubscription{ServerID: "s", ActorID: "owner"})
	<-done
	select {
	case packet := <-received:
		if packet != "\xff\xff\xff\xffrcon\nfixture-password status" {
			t.Fatal("non-status polling")
		}
	default:
		t.Fatal("no read-only poll")
	}
	server, _ := s.Server(ctx, "s")
	v := m.Public(ctx, server)
	if v.Status != "ready" || len(v.Players) != 2 || v.Players[0].Score != 200 || v.Players[1].Kills == nil || *v.Players[1].Kills != 7 || *v.Players[1].Deaths != 3 || *v.Players[0].Kills != 0 {
		t.Fatal(v)
	}
	healthy = false
	v = m.Public(ctx, server)
	if v.Players[1].Kills != nil {
		t.Fatal("unhealthy source exposed K/D")
	}
	healthy = true
	v = m.Public(ctx, server)
	if v.Players[1].Kills == nil {
		t.Fatal("public projection mutated cached values")
	}
	m.mu.Lock()
	cached := m.snapshots["s"]
	stale := cached
	stale.CheckedAt = time.Now().Add(-91 * time.Second).UnixMilli()
	m.snapshots["s"] = stale
	m.mu.Unlock()
	if v = m.Public(ctx, server); v.Status != "stale" || len(v.Players) != 0 {
		t.Fatal("stale roster leaked", v)
	}
	m.mu.Lock()
	m.snapshots["s"] = cached
	m.mu.Unlock()
	if _, err = s.DB.Exec(`UPDATE current_matches SET match_id='same-map-restart' WHERE server_id='s'`); err != nil {
		t.Fatal(err)
	}
	if v = m.Public(ctx, server); v.Status != "waiting" || len(v.Players) != 0 {
		t.Fatal("old same-map match roster leaked", v)
	}
	body, _ := json.Marshal(v)
	for _, secret := range []string{"fixture-password", "192.0.2.1", "abc12345", "GUID"} {
		if strings.Contains(string(body), secret) {
			t.Fatal("public privacy boundary")
		}
	}
	if _, err = s.DB.Exec(`UPDATE users SET role='viewer' WHERE id='owner'`); err != nil {
		t.Fatal(err)
	}
	if v = m.Public(ctx, server); v.Status != "disabled" || len(v.Players) != 0 {
		t.Fatal("revoked actor data remained public")
	}
}
