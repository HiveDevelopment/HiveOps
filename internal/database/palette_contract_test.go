package database

import (
	"context"
	"errors"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider last. Its servers sort before the ones earlier contracts left.
func checkPaletteContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, s.Bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	owner, viewer := User{ID: "find-owner", Role: "owner"}, User{ID: "find-viewer", Role: "viewer"}
	exec(`DELETE FROM server_publication`)
	for _, u := range []User{owner, viewer} {
		exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,'x',?,1)`, u.ID, u.ID, u.Role)
	}
	for i, id := range []string{"find-a", "find-b", "find-c"} {
		exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,1,'iw4x',1)`, id, "Findable "+id, id+".invalid")
		published := 0
		if id != "find-b" {
			published = 1
		}
		exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES (?,?,0,0,?,0)`, id, published, 1-i/2)
	}
	if err := s.ReplaceServerAccess(ctx, owner.ID, viewer.ID, []ServerAccess{{ServerID: "find-a"}}); err != nil {
		t.Fatal(err)
	}
	position := int64(970000)
	see := func(server, guid, name string, at int64) string {
		t.Helper()
		position++
		event, id := "find-"+guid+name+server, identity.ID("iw4x", guid)
		exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) SELECT ?,?,MIN(id),?,'ChatMessage','{}',? FROM ingestion_sources`, event, server, position, at)
		exec(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES (?,?,?,'iw4x',?,?,?,?)`, event, id, server, guid, name, at, position)
		return id
	}
	whole := see("find-a", "findguid1", "Zed_1", 10)
	starts := see("find-a", "findguid2", "zed_1x", 20)
	inside := see("find-a", "findguid3", "the Zed_1", 30)
	renamed := see("find-a", "findguid4", "old ZED_1", 40)
	see("find-a", "findguid4", "Quill", 50)
	see("find-a", "findguid5", "Zedd1", 60) // "_" is not a wildcard
	hidden := see("find-b", "findguid6", "Zed_1 hidden", 70)
	see("find-b", "findguid1", "Secretly", 80)
	unshared := see("find-c", "findguid7", "Zed_1 unshared", 90)

	names := func(list []FoundName, err error, want ...string) {
		t.Helper()
		if err != nil || len(list) != len(want) {
			t.Fatal(len(list), len(want), list, err)
		}
		for i, v := range list {
			if v.ID != want[i] {
				t.Fatal("order", i, list)
			}
		}
	}
	staff, err := s.PaletteNames(ctx, viewer.ID, "zed_1", 9)
	names(staff, err, whole, starts, inside, renamed)
	if staff[3].Name != "Quill" || staff[3].Matched != "old ZED_1" || staff[0].Matched != "" || staff[0].Public {
		t.Fatal(staff)
	}
	list, err := s.PaletteNames(ctx, viewer.ID, "zed_1", 2)
	names(list, err, whole, starts)
	list, err = s.PaletteNames(ctx, viewer.ID, "findguid4", 9)
	names(list, err, renamed)
	if list[0].Matched != "" {
		t.Fatal(list)
	}
	list, err = s.PaletteNames(ctx, viewer.ID, "secretly", 9)
	names(list, err)
	list, err = s.PaletteNames(ctx, owner.ID, "zed_1", 9)
	names(list, err, unshared, hidden, starts, inside, whole, renamed)
	if _, err = s.PaletteNames(ctx, "", "zed_1", 9); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	// Visitors get neither earlier names, GUIDs, nor servers without shared profiles.
	list, err = s.PublicPaletteNames(ctx, "zed_1", 9)
	names(list, err, whole, starts, inside)
	if !list[0].Public || list[0].Matched != "" {
		t.Fatal(list)
	}
	list, err = s.PublicPaletteNames(ctx, "findguid", 9)
	names(list, err)

	servers, err := s.PublicPaletteServers(ctx, "FINDABLE", 9)
	if err != nil || len(servers) != 2 || servers[0].Place != 1 || servers[1].ID != "find-c" || servers[1].Place != 2 {
		t.Fatal(servers, err)
	}

	penalty := func(id, server, name, reason string, at int64) {
		t.Helper()
		exec(`INSERT INTO player_penalties(id,server_id,player_id,guid,name,kind,reason,automatic,actor_id,actor_name,created_at,expires_at,lifted_at,lifted_by,lifted_name,lift_reason) VALUES (?,?,?,'findguid1',?,'ban',?,0,'x','x',?,0,0,'','','')`, id, server, whole, name, reason, at)
	}
	penalty("find-p1", "find-a", "Zed_1", "findable aim", 1)
	penalty("find-p2", "find-b", "Zed_1", "findable hidden", 2)
	penalty("find-p3", "", "Secretly", "findable everywhere", 3)
	found, err := s.PalettePenalties(ctx, viewer, "findable", 9)
	if err != nil || len(found) != 2 || found[0].ID != "find-p3" || found[0].Name != "findguid1" || found[1].ServerName != "Findable find-a" {
		t.Fatal(found, err)
	}
	if found, err = s.PalettePenalties(ctx, viewer, "secretly", 9); err != nil || len(found) != 0 {
		t.Fatal("hidden name confirmed", found, err)
	}
	if found, err = s.PalettePenalties(ctx, owner, "secretly", 9); err != nil || len(found) != 1 || found[0].Name != "Secretly" {
		t.Fatal(found, err)
	}

	for _, server := range []string{"find-a", "find-b"} {
		if _, err = s.AddReport(ctx, Report{ServerID: server, ReporterID: "r", ReporterName: "Bob", TargetID: whole, TargetName: "Zed_1", Reason: "findable " + server}, 0, 1); err != nil {
			t.Fatal(err)
		}
	}
	reports, err := s.PaletteReports(ctx, viewer.ID, "FINDABLE", 9)
	if err != nil || len(reports) != 1 || reports[0].ServerName != "Findable find-a" || !reports[0].Open {
		t.Fatal(reports, err)
	}
	if _, err = s.PaletteAccounts(ctx, viewer.ID, "find", 9); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	if accounts, err := s.PaletteAccounts(ctx, owner.ID, "FIND-", 9); err != nil || len(accounts) != 2 {
		t.Fatal(accounts, err)
	}
}
