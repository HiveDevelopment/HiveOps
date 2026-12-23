package database

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Runs on every provider after the script contract and reuses its accounts.
func checkPluginContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		must(s.SavePlugin(ctx, "penalty-owner", "one", PluginRecord{`{"text":"日本語"}`, []string{"guard-b", "first"}}))
	}
	must(s.SavePlugin(ctx, "penalty-owner", "two", PluginRecord{`{}`, nil}))
	if err := s.SavePlugin(ctx, "guard-admin", "one", PluginRecord{`{}`, nil}); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	if err := s.SavePlugin(ctx, "penalty-owner", "one", PluginRecord{`{}`, []string{"no-such-server"}}); err == nil {
		t.Fatal("unknown server accepted")
	}
	list, err := s.Plugins(ctx)
	must(err)
	if v := list["one"]; len(list) != 2 || v.Payload != `{"text":"日本語"}` || !slices.Equal(v.Servers, []string{"first", "guard-b"}) || len(list["two"].Servers) != 0 {
		t.Fatal(list)
	}

	// The journal of some servers, in parts of any size, is the journal without the others.
	for i, server := range []string{"guard-b", "first", "guard-b"} {
		cp, err := s.Source(ctx, "plugin-journal-"+server, server)
		must(err)
		next := cp
		next.Position, next.Anchor = cp.Position+1, "x"
		must(s.AppendEvents(ctx, cp, next, []Event{{ID: "plugin-journal-" + string(rune('a'+i)), ServerID: server, SourceID: cp.SourceID, Position: cp.Position, Kind: "Unparsed", Payload: `{"raw_base64":"dGVzdA=="}`, IngestedAt: 8000}}))
	}
	var through int64
	must(s.DB.QueryRowContext(ctx, `SELECT MAX(sequence) FROM event_outbox`).Scan(&through))
	rows, err := s.DB.QueryContext(ctx, `SELECT o.sequence,e.server_id FROM event_outbox o JOIN events e ON e.id=o.event_id ORDER BY o.sequence`)
	must(err)
	all := map[string][]int64{}
	for rows.Next() {
		var sequence int64
		var server string
		must(rows.Scan(&sequence, &server))
		all[server] = append(all[server], sequence)
	}
	must(rows.Err())
	rows.Close()
	if len(all) < 2 || len(all["first"]) < 3 {
		t.Fatal("too little to test with", len(all), len(all["first"]))
	}
	for _, limit := range []int{1, 2, 7, 100000} {
		for server, want := range all {
			got, at := []int64{}, int64(0)
			for {
				lines, next, err := s.JournalLines(ctx, []string{server}, at, limit)
				must(err)
				for _, v := range lines {
					if v.Server != server || v.Game == "" {
						t.Fatal("line of another server", v.Server)
					}
					got = append(got, v.Sequence)
				}
				at = next
				if len(lines) < limit {
					break
				}
			}
			if at != through || !slices.Equal(got, want) {
				t.Fatal(server, limit, at, through, len(got), len(want))
			}
		}
	}
}
