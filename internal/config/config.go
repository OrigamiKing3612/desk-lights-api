package config

import (
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

type Config struct {
	Listen  string
	Adapter string
	Address string
	Token   string
	Timeout time.Duration
}

func env(key, fallback string) string {
	value := os.Getenv(key)
	if value != "" {
		return value
	}
	return fallback
}

func Load() (Config, error) {
	cfg := Config{
		Listen:  env("LIGHTS_LISTEN_ADDR", "127.0.0.1:8089"),
		Adapter: env("LIGHTS_ADAPTER", "hci0"),
		Address: strings.ToUpper(env("LIGHTS_ADDRESS", "BE:67:00:69:0E:9D")),
		Token:   os.Getenv("LIGHTS_API_TOKEN"),
		Timeout: 0,
	}

	var err error
	cfg.Timeout, err = time.ParseDuration(env("LIGHTS_TIMEOUT", "10s"))
	if err != nil || cfg.Timeout <= 0 || cfg.Timeout > time.Minute {
		return cfg, fmt.Errorf("LIGHTS_TIMEOUT must be greater than zero and at most one minute")
	}
	if len(cfg.Token) < 32 {
		return cfg, fmt.Errorf("LIGHTS_API_TOKEN must be at least 32 characters")
	}
	if mac, err := net.ParseMAC(cfg.Address); err != nil || len(mac) != 6 || strings.Count(cfg.Address, ":") != 5 {
		return cfg, fmt.Errorf("LIGHTS_ADDRESS must be a Bluetooth address such as BE:67:00:69:0E:9D")
	}
	if strings.ContainsRune(cfg.Adapter, '/') {
		return cfg, fmt.Errorf("LIGHTS_ADAPTER must be an adapter name such as hci0")
	}
	return cfg, nil
}
