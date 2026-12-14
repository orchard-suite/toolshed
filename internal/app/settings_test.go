package app

import (
	"strings"
	"testing"
)

func TestLoadNamesEveryBadSetting(t *testing.T) {
	_, err := Load(func(k string) string {
		return map[string]string{"DATABASE_AUTH": "magic", "PUBLIC_URL": "toolshed", "DEVICE_CA_FILE": "/ca.pem", "TOOLSHED_REPORT_EVERY_MINUTES": "1"}[k]
	})
	if err == nil {
		t.Fatal("bad settings were taken")
	}
	for _, name := range []string{"DATABASE_URL", "DATABASE_AUTH", "PUBLIC_URL", "TOOLSHED_REPORT_EVERY_MINUTES"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not named in %v", name, err)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	s, err := Load(func(k string) string { return map[string]string{"DATABASE_URL": "postgres://x"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	if s.Addr != ":8081" || s.ReportEvery.Hours() != 1 {
		t.Errorf("%+v", s)
	}
}
