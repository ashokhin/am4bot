package api

import (
	"encoding/json"
	"testing"
)

func TestValidateExtraConfig(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "empty", raw: ""},
		{name: "empty object", raw: `{}`},
		{name: "tuning fields", raw: `{"fuel_critical_percent":15,"budget_percent":{"fuel":50},"log_level":"debug"}`},
		{name: "numeric alliance ids", raw: `{"alliance_ids":["123","456"]}`},
		{name: "non-numeric alliance id", raw: `{"alliance_ids":["12a"]}`, wantErr: true},
		{name: "null", raw: `null`, wantErr: true},
		{name: "array", raw: `[]`, wantErr: true},
		{name: "invalid json", raw: `{`, wantErr: true},
		{name: "game password override", raw: `{"password":"x"}`, wantErr: true},
		{name: "game url override", raw: `{"url":"https://example.com/"}`, wantErr: true},
		{name: "case-insensitive match", raw: `{"Username":"someone-else"}`, wantErr: true},
		{name: "schedule override", raw: `{"cron_schedules":["not a cron"]}`, wantErr: true},
		{name: "metrics address override", raw: `{"prometheus_address":":1"}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateExtraConfig(json.RawMessage(tt.raw))
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateExtraConfig(%s) error = %v, wantErr %v", tt.raw, err, tt.wantErr)
			}
		})
	}
}

func TestValidateGameURL(t *testing.T) {
	for _, ok := range []string{"https://www.airlinemanager.com/", "http://localhost:8080/game"} {
		if err := validateGameURL(ok); err != nil {
			t.Errorf("validateGameURL(%q) error = %v, want nil", ok, err)
		}
	}

	for _, bad := range []string{"", "www.airlinemanager.com", "file:///etc/passwd", "javascript:alert(1)", "https://"} {
		if err := validateGameURL(bad); err == nil {
			t.Errorf("validateGameURL(%q) = nil, want an error", bad)
		}
	}
}

func TestValidateTimeoutSeconds(t *testing.T) {
	for _, ok := range []int{1, 180, maxTimeoutSeconds} {
		if err := validateTimeoutSeconds(ok); err != nil {
			t.Errorf("validateTimeoutSeconds(%d) error = %v, want nil", ok, err)
		}
	}

	for _, bad := range []int{-1, 0, maxTimeoutSeconds + 1} {
		if err := validateTimeoutSeconds(bad); err == nil {
			t.Errorf("validateTimeoutSeconds(%d) = nil, want an error", bad)
		}
	}
}
