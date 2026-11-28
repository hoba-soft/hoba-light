package storage

import "github.com/hoba-soft/hoba-light/internal/config"

func loadConfig(name string) (Config, error) { return config.Load(name) }
