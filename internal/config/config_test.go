package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"APP_BASE_PATH": "/finance/", "BACKUP_TIME": "04:30"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.BasePath != "/finance" || c.BackupHour != 4 || c.BackupMinute != 30 ||
		c.SessionTTL != 720*time.Hour || c.Location.String() != "Europe/Kyiv" || c.IsProd() {
		t.Fatalf("%+v", c)
	}
}

func TestLoadInvalid(t *testing.T) {
	for k, v := range map[string]string{
		"APP_ENV": "staging", "APP_BASE_PATH": "finance", "BACKUP_TIME": "25:00",
		"SESSION_TTL": "forever", "ALLOW_REGISTRATION": "maybe", "APP_PUBLIC_URL": "/x", "TZ": "Mars/Base",
	} {
		if _, err := Load(env(map[string]string{k: v})); err == nil {
			t.Errorf("%s=%s: expected error", k, v)
		}
	}
}
