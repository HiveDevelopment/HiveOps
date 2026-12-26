package database

import (
	"context"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"os"
	"testing"
)

// The same behavioral contract runs against real providers in CI. Locally the
// network providers are opt-in and must point to a disposable test database.
func TestProviderContract(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgresql", "mysql", "mariadb"} {
		t.Run(provider, func(t *testing.T) {
			dsn := os.Getenv("HIVEOPS_TEST_" + map[string]string{"postgresql": "POSTGRESQL", "mysql": "MYSQL", "mariadb": "MARIADB"}[provider] + "_DSN")
			if provider != "sqlite" && dsn == "" {
				t.Skip("no disposable database configured")
			}
			s, err := Open(context.Background(), config.Config{Provider: provider, DSN: dsn, DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.DB.Close()
			ctx := context.Background()
			for _, table := range []string{"cheat_detections", "script_servers", "script_settings", "plugin_files", "plugin_schema", "imported_player_stats", "imported_stat_servers", "imported_chat", "imported_servers", "imported_players", "player_map_stats", "player_match_stats", "player_killstreak_stats", "player_hit_stats", "player_weapon_stats", "player_stats", "stat_sources", "stats_streams", "plugin_servers", "plugin_settings", "site_images", "site_settings", "account_security", "api_keys", "player_tags", "tags", "player_pictures", "message_settings", "message_servers", "offline_messages", "alert_dismissals", "server_alerts", "announcements", "discord_channels", "protection_settings", "protection_servers", "player_notes", "player_addresses", "address_bans", "player_exemptions", "penalty_links", "protection_events", "chat_settings", "chat_servers", "player_ranks", "account_players", "player_reports", "chat_commands", "penalty_deliveries", "player_penalties", "server_moderators", "player_match_presence", "player_sessions", "player_session_live_sources", "player_session_sources", "server_publication", "player_observations", "server_access", "population_maps", "roster_subscriptions", "match_counts", "current_matches", "community_activity", "server_population", "rcon_settings", "rcon_commands", "event_outbox", "player_aliases", "players", "log_streams", "events", "ingestion_sources", "sessions", "audit_log", "game_servers", "users"} {
				if _, err := s.DB.ExecContext(ctx, "DELETE FROM "+table); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE player_history_progress SET cursor_sequence=0,through_sequence=0 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE player_session_progress SET cursor_sequence=0 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE stat_progress SET cursor_sequence=0 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx); err != nil {
				t.Fatal("migration rerun", err)
			}
			_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`), "test-owner", "owner", "not-a-real-hash", "owner", 1)
			if err != nil {
				t.Fatal(err)
			}
			u, err := s.UserByName(ctx, "owner")
			if err != nil || u.ID != "test-owner" {
				t.Fatalf("user lookup: %v %v", u, err)
			}
			if err := s.ChangePassword(ctx, u.ID, u.PasswordHash, "replacement-hash", "local-console", "auth.password.reset"); err != nil {
				t.Fatal("password reset", err)
			}
			passwordTx, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.LockPassword(ctx, passwordTx, u.ID, "replacement-hash"); err != nil {
				t.Fatal("current password lock", err)
			}
			passwordTx.Rollback()
			if err := s.ChangePassword(ctx, u.ID, u.PasswordHash, "stale-hash", "local-console", "auth.password.reset"); err != ErrPasswordChanged {
				t.Fatal("stale password reset", err)
			}
			tx, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), "rollback", "Rollback", "localhost", 28960, "iw4x", 1)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			servers, err := s.Servers(ctx)
			if err != nil || len(servers) != 0 {
				t.Fatalf("rollback failed: %v %v", servers, err)
			}
			_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), "first", "Test server", "localhost", 28960, "iw4x", 1)
			if err != nil {
				t.Fatal(err)
			}
			settings := RCONSettings{ServerID: "first", Transport: "legacy", BoundHost: "localhost", BoundPort: 28960, PeerIP: "127.0.0.1", Credential: "opaque-test-envelope", Revision: "fixture", AllowControl: false, UpdatedAt: 1}
			settings.RosterPolling = true
			if err := s.SaveRCONSettings(ctx, settings, "test-owner"); err != nil {
				t.Fatal("RCON settings save", err)
			}
			loaded, err := s.RCONSettings(ctx, "first")
			if err != nil || loaded != settings {
				t.Fatal("RCON settings round trip", loaded, err)
			}
			subscriptions, err := s.RosterSubscriptions(ctx)
			if err != nil || len(subscriptions) != 1 || subscriptions[0].ActorID != "test-owner" {
				t.Fatal("roster authorization contract", subscriptions, err)
			}
			clients, capacity := 3, 18
			if err := s.SavePopulation(ctx, "first", PopulationSample{ObservedAt: 60000, Status: "online", Clients: &clients, Capacity: &capacity, Map: "mp_rust"}); err != nil {
				t.Fatal("population contract", err)
			}
			history, err := s.Population(ctx, "first", 0)
			if err != nil || len(history) != 1 || history[0].Clients == nil || *history[0].Clients != 3 {
				t.Fatal(history, err)
			}
			if _, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,?,?,?,?,?)`), "chat", "first", "chat", "fixture-player", "Name", "hello", 1); err != nil {
				t.Fatal(err)
			}
			community, err := s.CommunityActivity(ctx, "first", true)
			if err != nil || len(community) != 1 || community[0].Message != "hello" {
				t.Fatal(community, err)
			}
			community, err = s.CommunityActivity(ctx, "first", false)
			if err != nil || len(community) != 0 {
				t.Fatal("chat publication switch", community, err)
			}
			command := RCONCommand{ID: "fixture-command", ServerID: "first", ActorID: "test-owner", Action: "status", State: "queued", RequestedAt: 1}
			if err := s.CreateRCONCommand(ctx, command); err != nil {
				t.Fatal(err)
			}
			if err := s.StartRCONCommand(ctx, command.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.RecoverRCONCommands(ctx); err != nil {
				t.Fatal(err)
			}
			interrupted, err := s.RCONCommand(ctx, command.ID)
			if err != nil || interrupted.State != "unknown" {
				t.Fatal("RCON recovery", interrupted, err)
			}
			_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), "second", "Duplicate", "localhost", 28960, "iw4x", 1)
			if err == nil {
				t.Fatal("duplicate endpoint accepted")
			}
			_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`), "expired", "test-owner", 1)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Session(ctx, "expired"); err == nil {
				t.Fatal("expired session authenticated")
			}
			if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`), "password-session", u.ID, 9999999999); err != nil {
				t.Fatal(err)
			}
			if err := s.ChangePassword(ctx, u.ID, "replacement-hash", "final-hash", u.ID, "auth.password.change"); err != nil {
				t.Fatal("self password change", err)
			}
			if _, err := s.Session(ctx, "password-session"); err == nil {
				t.Fatal("password session survived")
			}
			cp, err := s.Source(ctx, "source", "first")
			if err != nil {
				t.Fatal(err)
			}
			next := cp
			next.Position = 100
			next.Anchor = "test-anchor"
			event := Event{ID: "event", ServerID: "first", SourceID: "source", Kind: "PlayerConnected", Payload: `{"fields":{"guid":"provider-player","name":"Unicode café 日本語"}}`, IngestedAt: 1}
			if err := s.AppendEvents(ctx, cp, next, []Event{event}); err != nil {
				t.Fatal("event/checkpoint commit", err)
			}
			if err := s.AppendEvents(ctx, cp, next, []Event{event}); err == nil {
				t.Fatal("stale checkpoint accepted")
			}
			events, err := s.Events(ctx, "first")
			if err != nil || len(events) != 1 || events[0].Payload != event.Payload {
				t.Fatalf("stored event mismatch: %v %v", events, err)
			}
			cp, err = s.Source(ctx, "source", "first")
			if err != nil || cp.Position != 100 || cp.Anchor != "test-anchor" {
				t.Fatalf("checkpoint %+v %v", cp, err)
			}
			next = cp
			next.Position = 200
			invalid := event
			invalid.ID = "invalid"
			invalid.SourceID = "missing-source"
			if err := s.AppendEvents(ctx, cp, next, []Event{invalid}); err == nil {
				t.Fatal("invalid event foreign key accepted")
			}
			restored, err := s.Source(ctx, "source", "first")
			if err != nil || restored.Position != 100 {
				t.Fatalf("failed transaction advanced checkpoint %+v %v", restored, err)
			}
			stream := Stream{ID: "live-stream", ServerID: "first", SourceID: "generation-1", FileIdentity: "file-1", Generation: 1}
			if err := s.AdvanceStream(ctx, Stream{}, stream, nil); err != nil {
				t.Fatal("register live stream", err)
			}
			replacement := stream
			replacement.Generation = 2
			replacement.SourceID = "generation-2"
			replacement.FileIdentity = "file-2"
			boundary := Event{ID: "boundary", ServerID: "first", SourceID: replacement.SourceID, Position: -1, Kind: "LogStreamReset", Payload: `{}`, IngestedAt: 2}
			if err := s.AdvanceStream(ctx, stream, replacement, &boundary); err != nil {
				t.Fatal("advance live stream", err)
			}
			stored, err := s.Stream(ctx, stream.ID, false)
			if err != nil || stored.Generation != 2 || stored.FileIdentity != "file-2" {
				t.Fatalf("stored stream %+v %v", stored, err)
			}
			activity, err := s.Activity(ctx, 0)
			if err != nil || len(activity) != 2 || activity[0].Kind != "LogStreamReset" {
				t.Fatalf("durable outbox %+v %v", activity, err)
			}
			stale := replacement
			stale.SourceID = "generation-conflict"
			stale.Generation = 3
			if err := s.AdvanceStream(ctx, stream, stale, nil); err == nil {
				t.Fatal("stale stream generation accepted")
			}
			var leaked int
			if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM ingestion_sources WHERE id=?`), stale.SourceID).Scan(&leaked); err != nil || leaked != 0 {
				t.Fatal("failed transition leaked an ingestion source")
			}
			if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`), "scoped-staff", "scoped-staff", "unused", "admin", 1); err != nil {
				t.Fatal(err)
			}
			if err := s.ReplaceServerAccess(ctx, "test-owner", "scoped-staff", []ServerAccess{{ServerID: "first", Manage: true, RCONRead: true, RCONExecute: true}}); err != nil {
				t.Fatal("access contract", err)
			}
			if allowed, err := s.ServerAllowed(ctx, "scoped-staff", "first", "rcon.execute"); err != nil || !allowed {
				t.Fatal("scoped RCON contract", err)
			}
			if activity, err := s.ActivityForUser(ctx, 0, "scoped-staff"); err != nil || len(activity) != 2 {
				t.Fatal("scoped activity contract", err)
			}
			var eventSequence int64
			if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT sequence FROM event_outbox WHERE event_id=?`), "event").Scan(&eventSequence); err != nil {
				t.Fatal(err)
			}
			observationTx, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.LockPlayerHistory(ctx, observationTx); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := s.RecordPlayerObservations(ctx, observationTx, "event", "first", "iw4x", "PlayerConnected", map[string]string{"guid": "provider-player", "name": "Unicode café 日本語"}, 1, eventSequence); err != nil {
					t.Fatal(err)
				}
			}
			if err := observationTx.Commit(); err != nil {
				t.Fatal(err)
			}
			projected, err := s.SearchPlayers(ctx, User{ID: "scoped-staff"}, PlayerFilter{ServerID: "first", Text: "café"}, 1, 100)
			if err != nil || len(projected.Items) != 1 || projected.Items[0].Observations != 1 {
				t.Fatal("scoped player query contract", projected, err)
			}
			profile, err := s.ScopedPlayerProfile(ctx, "scoped-staff", "first", projected.Items[0].ID)
			if err != nil || len(profile.Aliases) != 1 || len(profile.Servers) != 1 {
				t.Fatal("scoped profile contract", profile, err)
			}
			policy := Publication{true, true, true, true, true}
			if err := s.ReplacePublication(ctx, "test-owner", "first", policy); err != nil {
				t.Fatal("publication contract", err)
			}
			if got, err := s.Publication(ctx, "first"); err != nil || got != policy {
				t.Fatal("publication round trip", got, err)
			}
			if err := s.ReplacePublication(ctx, "scoped-staff", "first", Publication{}); err != ErrAccessDenied {
				t.Fatal("non-owner publication accepted", err)
			}
			if list, err := s.PublicServers(ctx); err != nil || len(list) != 1 || !list[0].Join {
				t.Fatal("public server contract", list, err)
			}
			if list, err := s.PublicPlayers(ctx, "café"); err != nil || len(list) != 1 || list[0].Observations != 1 {
				t.Fatal("public player contract", list, err)
			}
			if p, err := s.PublicPlayer(ctx, projected.Items[0].ID); err != nil || p.Observations != 1 {
				t.Fatal("public profile contract", p, err)
			}
			if page, err := s.PublicServerPage(ctx, 1, 1); err != nil || page.Total != 1 || len(page.Items) != 1 || page.HasNext {
				t.Fatal("public server page contract", page, err)
			}
			if page, err := s.PublicPlayerPage(ctx, "café", 1, 1); err != nil || page.Total != 1 || len(page.Items) != 1 || page.HasNext {
				t.Fatal("public player page contract", page, err)
			}
			if page, err := s.PublicPlayerPage(ctx, "café", 2, 1); err != nil || page.Total != 1 || len(page.Items) != 0 || page.HasNext {
				t.Fatal("empty public page contract", page, err)
			}
			if err := s.ReplacePublication(ctx, "test-owner", "first", Publication{}); err != nil {
				t.Fatal(err)
			}
			if list, err := s.PublicPlayers(ctx, ""); err != nil || len(list) != 0 {
				t.Fatal("hidden public profiles", list, err)
			}
			checkSessionContract(t, s)
			checkPenaltyContract(t, s)
			checkChatContract(t, s)
			checkProtectionContract(t, s)
			checkMessageContract(t, s)
			checkSiteContract(t, s)
			checkScriptContract(t, s)
			checkPluginContract(t, s)
			checkPaletteContract(t, s)
			checkStatsContract(t, s)
			checkImportContract(t, s)
			if err := s.ReplaceServerAccess(ctx, "test-owner", "scoped-staff", nil); err != nil {
				t.Fatal(err)
			}
			if servers, err := s.VisibleServers(ctx, "scoped-staff"); err != nil || len(servers) != 0 {
				t.Fatal("access revoke contract", err)
			}
		})
	}
}
