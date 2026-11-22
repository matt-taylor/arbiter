package behavioralrecord

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the writer process environment.
type Config struct {
	Enabled bool
	LokiURL string
	DBDSN   string
	Poll    time.Duration
}

func LoadConfig() (Config, error) {
	cfg := Config{
		Enabled: os.Getenv("BP_WRITER_ENABLED") == "true",
		LokiURL: getenv("BP_WRITER_LOKI_URL", "http://192.168.4.27:3100"),
		DBDSN:   os.Getenv("BP_WRITER_DB_DSN"),
		Poll:    time.Duration(getenvInt("BP_WRITER_POLL_SECONDS", 60)) * time.Second,
	}
	if !cfg.Enabled {
		return cfg, nil
	}
	if cfg.DBDSN == "" {
		return cfg, fmt.Errorf("BP_WRITER_DB_DSN is required when the writer is enabled")
	}
	cfg.DBDSN = ensureDSN(cfg.DBDSN)
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func ensureDSN(dsn string) string {
	if strings.Contains(dsn, "parseTime=true") && (strings.Contains(dsn, "loc=UTC") || strings.Contains(dsn, "loc=utc")) {
		return dsn
	}
	extra := ""
	if !strings.Contains(dsn, "parseTime=true") {
		extra += "parseTime=true"
	}
	if !strings.Contains(dsn, "loc=UTC") && !strings.Contains(dsn, "loc=utc") {
		if extra != "" {
			extra += "&"
		}
		extra += "loc=UTC"
	}
	if strings.Contains(dsn, "?") {
		return dsn + "&" + extra
	}
	return dsn + "?" + extra
}
