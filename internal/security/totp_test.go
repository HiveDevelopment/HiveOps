package security

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// The expected values are RFC 6238 appendix B, shortened to six digits.
func TestAuthenticatorCodes(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for at, code := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		step, ok := CheckTOTP(secret, code, time.Unix(at, 0))
		if !ok || step != at/30 {
			t.Fatal(at, code, step, ok)
		}
		if _, ok = CheckTOTP(secret, code, time.Unix(at+61, 0)); ok {
			t.Fatal("old code accepted", at)
		}
	}
	for _, bad := range []string{"", "28708", "2870820", "abcdef"} {
		if _, ok := CheckTOTP(secret, bad, time.Unix(59, 0)); ok {
			t.Fatal("accepted", bad)
		}
	}
	if _, ok := CheckTOTP("", "287082", time.Unix(59, 0)); ok {
		t.Fatal("accepted an empty secret")
	}
	if a, b := NewTOTPSecret(), NewTOTPSecret(); a == b || len(a) != 32 {
		t.Fatal(a, b)
	}
	if v := TOTPAddress("My: Hive", "sam", "ABC"); !strings.HasPrefix(v, "otpauth://totp/My%20%20Hive:sam?") || !strings.Contains(v, "issuer=My%20%20Hive") {
		t.Fatal(v)
	}
	codes, hashes := NewBackupCodes("a", 10)
	if len(codes) != 10 || BackupCodeHash("a", strings.ToUpper(codes[0])) != hashes[0] || BackupCodeHash("b", codes[0]) == hashes[0] {
		t.Fatal(codes)
	}
}

func TestPolicyStaysWithinCeilings(t *testing.T) {
	p := Policy{"viewer": {"players.addresses": true, "players.read": false, "servers.manage": true}, "moderator": {"audit.read": true}, "owner": {"audit.read": false}}
	for _, c := range []struct {
		role, permission string
		want             bool
	}{{"viewer", "players.addresses", false}, {"viewer", "players.read", false}, {"viewer", "chat.read", true}, {"viewer", "servers.manage", false}, {"moderator", "audit.read", true}, {"owner", "audit.read", true}, {"admin", "rcon.console", false}, {"owner", "rcon.console", true}, {"stranger", "players.read", false}} {
		if p.Allowed(c.role, c.permission) != c.want {
			t.Fatal(c)
		}
	}
}
