package pipeline

import (
	"context"
	"encoding/json"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"strings"
	"testing"
)

func TestCommunityChatProjectionExcludesCommandsAndTeamChat(t *testing.T) {
	s, p := setup(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "chat-source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 1000
	lines := []string{"0:01 say;abc123;0;^2Name;Hello <script>; friend", "0:02 say;abc123;0;Name;^1!login private-password", "0:03 sayteam;abc123;0;Name;private team text", "0:04 say;abc123;0;Name;/private command", "0:05 J;abc123;0;Name"}
	events := make([]database.Event, 0, len(lines))
	for i, line := range lines {
		record := ingestion.Parse([]byte(line))
		events = append(events, database.Event{ID: line[:4], ServerID: "server", SourceID: cp.SourceID, Position: int64(i * 100), Kind: record.Kind, Payload: record.JSON(), IngestedAt: int64(i + 1)})
	}
	if err = s.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	if _, err = p.ProcessBatch(ctx); err != nil {
		t.Fatal(err)
	}
	activity, err := s.CommunityActivity(ctx, "server", true)
	if err != nil || len(activity) != 2 {
		t.Fatal(activity, err)
	}
	if activity[1].Name != "Name" || activity[1].Message != "Hello <script>; friend" {
		t.Fatal(activity)
	}
	wire, _ := json.Marshal(activity)
	for _, secret := range []string{"abc123", "private-password", "private team text", "private command", "raw_base64"} {
		if strings.Contains(string(wire), secret) {
			t.Fatal("private data projected", secret)
		}
	}
	hidden, err := s.CommunityActivity(ctx, "server", false)
	if err != nil || len(hidden) != 1 || hidden[0].Kind != "joined" {
		t.Fatal(hidden, err)
	}
	if n, err := p.ProcessBatch(ctx); err != nil || n != 0 {
		t.Fatal("replay", n, err)
	}
}
