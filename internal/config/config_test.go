package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDatabasePathEnvironmentOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(`telegram:
  token: "test-token"
  allowed_ids: [111, 222]
database:
  path: "local.db"
`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_PATH", "/data/giftbot.db")
	cfg := MustLoad(path)
	if cfg.Database.Path != "/data/giftbot.db" {
		t.Fatalf("database path = %q, want container volume path", cfg.Database.Path)
	}
	if cfg.Telegram.Token != "test-token" || len(cfg.Telegram.AllowedIDs) != 2 || cfg.Telegram.AllowedIDs[0] != 111 || cfg.Telegram.AllowedIDs[1] != 222 {
		t.Fatalf("instance config was not preserved: %+v", cfg.Telegram)
	}
	if err := os.Unsetenv("DATABASE_PATH"); err != nil {
		t.Fatal(err)
	}
	if cfg := MustLoad(path); cfg.Database.Path != "local.db" {
		t.Fatalf("database path without override = %q, want YAML path", cfg.Database.Path)
	}
}
