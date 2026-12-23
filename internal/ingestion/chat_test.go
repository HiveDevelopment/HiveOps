package ingestion

import "testing"

func TestInspectedPublicChatLayout(t *testing.T) {
	r := Parse([]byte("0:02 say;110000100000000;0;Player;hello; world"))
	if r.Kind != "ChatMessage" || r.Fields["message"] != "hello; world" || r.Fields["name"] != "Player" {
		t.Fatal(r)
	}
	for _, line := range []string{"0:02 sayteam;abc;0;Player;private team text", "0:02 say;abc;not-a-slot;Player;message", "say;abc;0;Player;message"} {
		if r := Parse([]byte(line)); r.Kind != "Unparsed" {
			t.Fatal("unsupported chat accepted", r)
		}
	}
}
