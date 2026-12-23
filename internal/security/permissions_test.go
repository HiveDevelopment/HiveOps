package security

import "testing"

func TestPermissionsDenyByDefault(t *testing.T) {
	for _, role := range []string{"viewer", "moderator", "admin", "owner"} {
		if !Allowed(role, "servers.read") {
			t.Fatalf("%s cannot read servers", role)
		}
		if Allowed(role, "unregistered.permission") {
			t.Fatal("unknown permission accepted")
		}
	}
	for _, role := range []string{"viewer", "moderator", "unknown", ""} {
		if Allowed(role, "servers.manage") || Allowed(role, "staff.manage") || Allowed(role, "audit.read") {
			t.Fatalf("%s granted a privileged permission", role)
		}
	}
	if !Allowed("admin", "servers.manage") || Allowed("admin", "staff.manage") || !Allowed("owner", "staff.manage") {
		t.Fatal("admin/owner boundaries incorrect")
	}
}
