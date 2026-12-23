package moderation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

func TestMutesFollowThePlayerAndEnd(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	f.play(t, "a", "0:01 J;abc12345;4;Alice")
	f.peer.set(map[int]string{4: "ABC12345", 5: "def67890"})
	f.issue(t, "mute", "abc12345", "a")
	f.settled(t, "abc12345", "sent")
	sent := strings.Join(f.peer.commands(), "|")
	if !strings.HasPrefix(sent, "status|muteClient 4") {
		t.Fatal(sent)
	}
	enforce := func(want string) {
		t.Helper()
		f.peer.mu.Lock()
		f.peer.got = nil
		f.peer.mu.Unlock()
		if err := f.enforce(ctx); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for want != "" && !strings.Contains(strings.Join(f.peer.commands(), "|"), want) {
			if time.Now().After(deadline) {
				t.Fatalf("%q not sent, got %q", want, f.peer.commands())
			}
			time.Sleep(5 * time.Millisecond)
		}
		// Let the explanation that follows a mute arrive before the next step.
		for seen := -1; seen != len(f.peer.commands()); time.Sleep(700 * time.Millisecond) {
			seen = len(f.peer.commands())
		}
		if got := f.peer.commands(); want == "" && len(got) != 0 {
			t.Fatal("unexpected", got)
		}
	}
	enforce("")
	// A new connection is told once more, in its new slot.
	f.play(t, "a", "0:10 Q;abc12345;4;Alice", "0:20 J;abc12345;7;Alice")
	f.peer.set(map[int]string{7: "abc12345"})
	enforce("muteClient 7")
	enforce("")
	// Nothing is sent for an ended mute until the player is there to receive it.
	f.peer.set(map[int]string{})
	if err := f.store.LiftPenalty(ctx, f.owner, f.latest(t, "abc12345").ID, "Calmed down", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	enforce("status")
	if strings.Contains(strings.Join(f.peer.commands(), "|"), "unmute") {
		t.Fatal("unmute sent without a slot")
	}
	if _, err := f.store.DB.Exec(`UPDATE penalty_deliveries SET next_attempt_at=0`); err != nil {
		t.Fatal(err)
	}
	f.peer.set(map[int]string{9: "abc12345"})
	enforce("unmute 9")
	for range 400 {
		if f.latest(t, "abc12345").Delivery.State == "released" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.settled(t, "abc12345", "released")
	enforce("")
	// A temporary mute ends by itself, and a newer mute keeps the player muted.
	f.issue(t, "mute", "abc12345", "a")
	f.settled(t, "abc12345", "sent")
	if _, err := f.store.DB.Exec(`UPDATE player_penalties SET kind='tempmute',expires_at=1 WHERE lifted_at=0`); err != nil {
		t.Fatal(err)
	}
	f.issue(t, "mute", "abc12345", "a")
	f.settled(t, "abc12345", "sent")
	enforce("")
	if _, err := f.store.DB.Exec(`UPDATE player_penalties SET kind='tempmute',expires_at=1 WHERE lifted_at=0`); err != nil {
		t.Fatal(err)
	}
	enforce("unmute 9")
	if _, muted, err := f.store.StandingPenalty(ctx, "a", identity.ID("iw4x", "abc12345"), database.PenaltyMute, time.Now().UnixMilli()); err != nil || muted {
		t.Fatal(muted, err)
	}
}

func TestFlagsAreNeverSent(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", "0:01 J;abc12345;4;Alice")
	f.issue(t, "flag", "abc12345", "a")
	if v := f.latest(t, "abc12345"); !v.Active || !v.Connected || !v.CanLift || v.Delivery.State != "none" || len(f.peer.commands()) != 0 {
		t.Fatal(v, f.peer.commands())
	}
}
