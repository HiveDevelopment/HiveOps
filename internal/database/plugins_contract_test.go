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
}
