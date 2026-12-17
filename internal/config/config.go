package config

import "github.com/ilyakaznacheev/cleanenv"

type Telegram struct {
	Token      string  `yaml:"token"`
	AllowedIDs []int64 `yaml:"allowed_ids"`
}

type Http struct {
	Port int `yaml:"port"`
}

type Database struct {
	Path string `yaml:"path" env:"DATABASE_PATH"`
}

type Config struct {
	Telegram Telegram `yaml:"telegram"`
	Http     Http     `yaml:"http"`
	Database Database `yaml:"database"`
}

func MustLoad(path string) Config {
	var cfg Config
	err := cleanenv.ReadConfig(path, &cfg)
	if err != nil {
		panic(err)
	}
	return cfg
}
