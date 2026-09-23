// Package config reads application settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env               string // development | production
	Addr              string
	BasePath          string // "" or "/finance" (no trailing slash)
	PublicURL         string
	DBPath            string
	BackupDir         string
	BackupHour        int
	BackupMinute      int
	BackupKeepDaily   int
	BackupKeepMonthly int
	AllowRegistration bool
	SessionTTL        time.Duration
	SessionIdleTTL    time.Duration
	TrustedProxy      bool
	Location          *time.Location
}

func (c *Config) IsProd() bool { return c.Env == "production" }

// Load reads config from env with defaults; getenv is os.Getenv in production.
func Load(getenv func(string) string) (*Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	getInt := func(key string, def int) int {
		n, err := strconv.Atoi(get(key, strconv.Itoa(def)))
		if err != nil || n < 0 {
			errs = append(errs, fmt.Errorf("%s: must be a non-negative integer", key))
		}
		return n
	}
	getBool := func(key string, def bool) bool {
		b, err := strconv.ParseBool(get(key, strconv.FormatBool(def)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: must be true/false", key))
		}
		return b
	}
	getDur := func(key string, def time.Duration) time.Duration {
		d, err := time.ParseDuration(get(key, def.String()))
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: must be a positive duration like 720h", key))
		}
		return d
	}

	c := &Config{
		Env:               get("APP_ENV", "development"),
		Addr:              get("APP_ADDR", ":8080"),
		BasePath:          strings.TrimRight(get("APP_BASE_PATH", ""), "/"),
		PublicURL:         get("APP_PUBLIC_URL", ""),
		DBPath:            get("DB_PATH", "./data/finance.db"),
		BackupDir:         get("BACKUP_DIR", "./backups"),
		BackupKeepDaily:   getInt("BACKUP_KEEP_DAILY", 14),
		BackupKeepMonthly: getInt("BACKUP_KEEP_MONTHLY", 12),
		AllowRegistration: getBool("ALLOW_REGISTRATION", false),
		SessionTTL:        getDur("SESSION_TTL", 720*time.Hour),
		SessionIdleTTL:    getDur("SESSION_IDLE_TTL", 168*time.Hour),
		TrustedProxy:      getBool("TRUSTED_PROXY", false),
	}

	if c.Env != "development" && c.Env != "production" {
		errs = append(errs, errors.New("APP_ENV: must be development or production"))
	}
	if c.BasePath != "" && (!strings.HasPrefix(c.BasePath, "/") || strings.ContainsAny(c.BasePath, "?#")) {
		errs = append(errs, errors.New("APP_BASE_PATH: must be empty or start with / (e.g. /finance)"))
	}
	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || u.Scheme == "" || u.Host == "" {
			errs = append(errs, errors.New("APP_PUBLIC_URL: must be an absolute URL"))
		}
	}
	bt, err := time.Parse("15:04", get("BACKUP_TIME", "03:00"))
	if err != nil {
		errs = append(errs, errors.New("BACKUP_TIME: must be HH:MM"))
	}
	c.BackupHour, c.BackupMinute = bt.Hour(), bt.Minute()

	loc, err := time.LoadLocation(get("TZ", "Europe/Kyiv"))
	if err != nil {
		errs = append(errs, fmt.Errorf("TZ: %w", err))
	}
	c.Location = loc

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}
