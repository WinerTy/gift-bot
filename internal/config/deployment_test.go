package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeploymentExamples(t *testing.T) {
	for _, name := range []string{"MINI_APP_ENABLED", "MINI_APP_URL", "HTTP_HOST", "HTTP_PORT", "DATABASE_PATH"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ file, url string }{
		{"bot-one.yaml.example", "https://gift.winerty.ru:9443"},
		{"bot-two.yaml.example", "https://gift.hellsoon.ru:9443"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "deploy", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			cfg := MustLoad(path)
			if !cfg.MiniApp.Enabled || cfg.MiniApp.URL != tc.url {
				t.Fatalf("wrong public URL: %+v", cfg.MiniApp)
			}
			if cfg.Http.Host != "127.0.0.1" || cfg.Http.Port != 8080 {
				t.Fatalf("wrong internal HTTP settings: %+v", cfg.Http)
			}
			if len(cfg.Telegram.AllowedIDs) == 0 || cfg.Telegram.Token == "" {
				t.Fatal("incomplete instance template")
			}
		})
	}
}
