package security

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestVaultBindingAndKeyFiles(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	v, err := NewVault(key)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := v.Seal([]byte("fixture-password"), "server-a")
	b, _ := v.Seal([]byte("fixture-password"), "server-a")
	if a == b || bytes.Contains([]byte(a), []byte("fixture-password")) {
		t.Fatal("envelope did not protect credential")
	}
	plain, err := v.Open(a, "server-a")
	if err != nil || string(plain) != "fixture-password" {
		t.Fatal("round trip", err)
	}
	if _, err = v.Open(a, "server-b"); err == nil {
		t.Fatal("different binding accepted")
	}
	other, _ := NewVault(bytes.Repeat([]byte{8}, 32))
	if _, err = other.Open(a, "server-a"); err == nil {
		t.Fatal("different key accepted")
	}
	path := filepath.Join(t.TempDir(), "master.key")
	if err = GenerateCredentialKeyFile(path); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	if err = GenerateCredentialKeyFile(path); err == nil {
		t.Fatal("existing key overwritten")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(original, after) {
		t.Fatal("key changed")
	}
	if key, err = ReadCredentialKey("", path); err != nil || len(key) != 32 {
		t.Fatal("generated key unreadable", err)
	}
	if err = os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadCredentialKey("", path); err == nil {
		t.Fatal("empty key file accepted")
	}
}
