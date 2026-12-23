package config

import "testing"

func TestConfigValidation(t *testing.T) {
	cleanConfigEnvironment(t)
	for _, key := range []string{"HIVEOPS_PUBLIC_CHAT", "HIVEOPS_MAP_ASSETS_DIR", "HIVEOPS_PUBLIC_WEB", "HIVEOPS_CREDENTIAL_KEY", "HIVEOPS_CREDENTIAL_KEY_FILE", "HIVEOPS_RCON_TIMEOUT_MS", "HIVEOPS_RCON_MIN_INTERVAL_MS", "HIVEOPS_RCON_WORKERS", "HIVEOPS_RCON_QUEUE_SIZE", "HIVEOPS_LISTEN", "HIVEOPS_DATABASE_PROVIDER", "HIVEOPS_DATABASE_DSN", "HIVEOPS_DATA_DIR", "HIVEOPS_SECURE_COOKIES", "HIVEOPS_SHADOW", "HIVEOPS_MONITORING", "HIVEOPS_LOG_SOURCES_FILE", "HIVEOPS_IMPORT_BATCH_PAUSE_MS"} {
		t.Setenv(key, "")
	}
	c, err := Load()
	if err != nil || c.Provider != "sqlite" || !c.Shadow || !c.PublicWeb || c.Listen != "127.0.0.1:8080" {
		t.Fatalf("defaults %+v %v", c, err)
	}
	t.Setenv("HIVEOPS_DATABASE_PROVIDER", "mariadb")
	if _, err = Load(); err == nil {
		t.Fatal("missing DSN accepted")
	}
	t.Setenv("HIVEOPS_DATABASE_DSN", "user:secret@tcp(localhost:3306)/hiveops")
	if _, err = Load(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIVEOPS_SHADOW", "perhaps")
	if _, err = Load(); err == nil {
		t.Fatal("invalid boolean accepted")
	}
}
