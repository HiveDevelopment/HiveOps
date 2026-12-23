package database

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the session contract, reusing its server, scoped
// account and observed player.
func checkPenaltyContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	player := identity.ID("iw4x", "session-player")
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) SELECT 'session-contract-1',?,'first','iw4x','session-player','Session café 日本語',11,1 WHERE NOT EXISTS(SELECT 1 FROM player_observations WHERE event_id='session-contract-1')`), player); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO users(id,username,password_hash,role,created_at) VALUES ('penalty-owner','penalty-owner','unused','owner',1)`); err != nil {
		t.Fatal(err)
	}
	owner := User{ID: "penalty-owner", Username: "penalty-owner", Role: "owner"}
	now := time.Now().UnixMilli()
	request := PenaltyRequest{PlayerID: player, ServerID: "first", Kind: PenaltyTempBan, Reason: "Contract café 日本語", DurationMinutes: 60, Confirm: true}
	first, actions, err := s.CreatePenalty(ctx, owner, request, now)
	if err != nil || len(actions) != 1 || first.ExpiresAt != now+3600000 {
		t.Fatal("temporary ban contract", first, actions, err)
	}
	if err = s.FinishDelivery(ctx, actions[0], "confirmed", strings.Repeat("é", 200), now); err != nil {
		t.Fatal("delivery contract", err)
	}
	request.Kind, request.DurationMinutes = PenaltyBan, 0
	ban, actions, err := s.CreatePenalty(ctx, owner, request, now+1)
	if err != nil {
		t.Fatal("permanent ban contract", err)
	}
	if _, _, err = s.CreatePenalty(ctx, owner, request, now+2); !errors.Is(err, ErrPenaltyConflict) {
		t.Fatal("duplicate ban accepted", err)
	}
	page, err := s.Penalties(ctx, owner, "first", player, "", false, 1, 10, now+3)
	if err != nil || page.Total != 2 || page.Items[0].ID != ban.ID || !page.Items[0].Active || page.Items[0].Delivery.State != "pending" || page.Items[1].Active || page.Items[1].LiftReason != "Replaced by a newer ban" || page.Items[1].Reason != "Contract café 日本語" {
		t.Fatal("history contract", page, err)
	}
	if err = s.FinishDelivery(ctx, actions[0], "not_connected", "", now); err != nil {
		t.Fatal(err)
	}
	// Reopen the finished connection as a current one to exercise enforcement.
	for _, q := range []string{
		`UPDATE player_sessions SET end_reason='' WHERE player_id='` + player + `'`,
		`UPDATE player_session_sources SET last_observed_at=9000000000000 WHERE server_id='first'`,
	} {
		if _, err = s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := s.ClaimBannedSessions(ctx, now+4, 16)
	if err != nil || len(claimed) != 1 || claimed[0].Penalty.ID != ban.ID || claimed[0].ServerID != "first" {
		t.Fatal("enforcement claim contract", claimed, err)
	}
	if again, err := s.ClaimBannedSessions(ctx, now+5, 16); err != nil || len(again) != 0 {
		t.Fatal("pending claim repeated", again, err)
	}
	if err = s.FinishDelivery(ctx, claimed[0], "failed", "fixture", now+5); err != nil {
		t.Fatal(err)
	}
	if again, err := s.ClaimBannedSessions(ctx, now+6, 16); err != nil || len(again) != 0 {
		t.Fatal("retry ignored backoff", again, err)
	}
	if again, err := s.ClaimBannedSessions(ctx, now+40000, 16); err != nil || len(again) != 1 {
		t.Fatal("retry after backoff", again, err)
	}
	if err = s.LiftPenalty(ctx, owner, ban.ID, "Appeal accepted", now+40001); err != nil {
		t.Fatal("lift contract", err)
	}
	if err = s.LiftPenalty(ctx, owner, ban.ID, "Again", now+40002); !errors.Is(err, ErrPenaltyConflict) {
		t.Fatal("double lift accepted", err)
	}
	if again, err := s.ClaimBannedSessions(ctx, now+9000000, 16); err != nil || len(again) != 0 {
		t.Fatal("lifted ban still enforced", again, err)
	}
	if err = s.RecoverPenaltyDeliveries(ctx); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM penalty_deliveries WHERE state='pending'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("interrupted delivery not reconciled", pending, err)
	}
	if _, err = s.DB.ExecContext(ctx, `UPDATE player_sessions SET end_reason='quit' WHERE end_reason=''`); err != nil {
		t.Fatal(err)
	}
}
