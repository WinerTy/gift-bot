package config

import (
	"fmt"
	"github.com/ilyakaznacheev/cleanenv"
	"net/url"
)

type Telegram struct {
	Token      string  `yaml:"token"`
	AllowedIDs []int64 `yaml:"allowed_ids"`
}

type Http struct {
	Host string `yaml:"host" env:"HTTP_HOST" env-default:"127.0.0.1"`
	Port int    `yaml:"port" env:"HTTP_PORT" env-default:"8080"`
}

type Database struct {
	Path string `yaml:"path" env:"DATABASE_PATH"`
}

type MiniApp struct {
	Enabled bool   `yaml:"enabled" env:"MINI_APP_ENABLED"`
	URL     string `yaml:"url" env:"MINI_APP_URL"`
}

func (c Config) Validate() error {
	if !c.MiniApp.Enabled {
		return nil
	}
	u, err := url.Parse(c.MiniApp.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("mini_app.url must be an HTTPS origin, for example https://gifts.example.com")
	}
	if c.Http.Port < 1 || c.Http.Port > 65535 {
		return fmt.Errorf("http.port must be between 1 and 65535")
	}
	return nil
}

type Config struct {
	Telegram Telegram `yaml:"telegram"`
	Http     Http     `yaml:"http"`
	Database Database `yaml:"database"`
	MiniApp  MiniApp  `yaml:"mini_app"`
}

func MustLoad(path string) Config {
	var cfg Config
	err := cleanenv.ReadConfig(path, &cfg)
	if err != nil {
		panic(err)
	}
	if err := cfg.Validate(); err != nil {
		panic(err)
	}
	return cfg
}
