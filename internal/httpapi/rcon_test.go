package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestRCONHTTPShadowAndPermissions(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true, CredentialKey: bytes.Repeat([]byte{5}, 32)}
	store, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.DB.Close()
	tokens := map[string]string{}
	for _, role := range []string{"owner", "admin", "viewer"} {
		if _, err = store.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`, role, role, "unused", role, 1); err != nil {
			t.Fatal(err)
		}
		token := security.Token()
		tokens[role] = token
		if _, err = store.DB.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`, security.HashToken(token), role, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	port := socket.LocalAddr().(*net.UDPAddr).Port
	if _, err = store.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`, "server", "Fixture", "127.0.0.1", port, "iw4x", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`INSERT INTO server_access(user_id,server_id,manage,rcon_read,rcon_execute) VALUES ('admin','server',1,1,1)`); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := rcon.New(ctx, store, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	handler := NewWithWorkers(store, cfg, log, Workers{RCON: engine})
	request := func(role, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-HiveOps-Request", "1")
		if token := tokens[role]; token != "" {
			req.Header.Set("Cookie", "hiveops_session="+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s as %s: want %d got %d %s", method, path, role, want, w.Code, w.Body.String())
		}
		return w
	}
	base := "/api/servers/server/rcon"
	request("", "GET", "/api/rcon", "", 401)
	request("viewer", "GET", base, "", 403)
	credential := `{"transport":"legacy","secret":"fixture-password","accept_legacy":true,"allow_control":true}`
	request("admin", "PUT", base, credential, 403)
	w := request("owner", "PUT", base, credential, 200)
	if strings.Contains(w.Body.String(), "fixture-password") || strings.Contains(w.Body.String(), "v1:") {
		t.Fatal("secret exposed")
	}
	request("owner", "POST", base+"/commands", `{"action":"map","map":"mp_rust","confirm":true,"read_only":true}`, 400)
	request("owner", "POST", base+"/commands", `{"action":"map","map":"mp_rust","confirm":true}`, 409)
	socket.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	buffer := make([]byte, 8192)
	if _, _, err = socket.ReadFrom(buffer); err == nil {
		t.Fatal("shadow mode sent a game command")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		socket.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, peer, e := socket.ReadFrom(buffer)
		if e == nil {
			socket.WriteTo([]byte("\xff\xff\xff\xffprint\nfixture status"), peer)
		}
	}()
	w = request("admin", "POST", base+"/commands", `{"action":"status"}`, 202)
	var record database.RCONCommand
	if err = json.Unmarshal(w.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	complete := false
	for time.Now().Before(deadline) {
		w = request("admin", "GET", base+"/commands/"+record.ID, "", 200)
		var result rcon.CommandView
		if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.State == "response_received" {
			complete = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	<-done
	if !complete {
		t.Fatal("status did not receive simulator output")
	}
}
