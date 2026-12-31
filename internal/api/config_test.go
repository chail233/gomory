package api

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const configBase = `{"base_url":"http://localhost","api_key":"test","model":"test"`

func TestStructConfigZeroValues(t *testing.T) {
	g := NewGomoryService()
	cfg := Config{BaseURL: "http://localhost", APIKey: "test", Model: "test"}
	if err := g.StartWithConfig(t.Context(), t.TempDir(), cfg); err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	want := GomoryConfig{TopK: 10, HalfLifeDays: 30, ForgettingIntervalHours: 24}
	if g.config != want {
		t.Fatalf("got %+v, want %+v", g.config, want)
	}
}

func TestConfigTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := loadConfig(path); !errors.Is(err, ErrConfigCreated) {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		TopK        int     `json:"top_k"`
		Rate        float64 `json:"reinforcement_rate"`
		Decay       bool    `json:"decay_enabled"`
		Days        float64 `json:"half_life_days"`
		Forgetting  bool    `json:"forgetting_enabled"`
		Threshold   float64 `json:"forgetting_threshold"`
		Hours       float64 `json:"forgetting_interval_hours"`
		MaxMemories *int    `json:"max_memories"`
	}
	if err := json.Unmarshal(data, &template); err != nil {
		t.Fatal(err)
	}
	if template.TopK != 10 || template.Rate != 0.1 || !template.Decay || template.Days != 30 ||
		!template.Forgetting || template.Threshold != 0.05 || template.Hours != 24 ||
		template.MaxMemories == nil || *template.MaxMemories != 0 {
		t.Fatalf("unexpected template %+v", template)
	}
}

func readTestConfig(t *testing.T, setting string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if setting != "" {
		setting = "," + setting
	}
	if err := os.WriteFile(path, []byte(configBase+setting+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	return loadConfig(path)
}

func rejectSettings(t *testing.T, settings ...string) {
	t.Helper()
	for _, setting := range settings {
		if _, err := readTestConfig(t, setting); err == nil {
			t.Errorf("accepted invalid setting %s", setting)
		}
	}
}

func TestTopKConfig(t *testing.T) {
	rejectSettings(t, `"top_k":0`, `"top_k":-1`, `"top_k":1.5`, `"top_k":"bad"`)
}

func TestReinforcementConfig(t *testing.T) {
	for _, tc := range []struct {
		setting string
		want    float64
	}{
		{"", 0.1}, {`"reinforcement_rate":0.2`, 0.2}, {`"reinforcement_rate":0`, 0}, {`"reinforcement_rate":1`, 1},
	} {
		cfg, err := readTestConfig(t, tc.setting)
		if err != nil || cfg.ReinforcementRate != tc.want {
			t.Errorf("setting %q: got %v, want %v, err %v", tc.setting, cfg.ReinforcementRate, tc.want, err)
		}
	}
	rejectSettings(t, `"reinforcement_rate":-0.01`, `"reinforcement_rate":1.01`, `"reinforcement_rate":"invalid"`)
}

func TestDecayConfig(t *testing.T) {
	cfg, err := readTestConfig(t, "")
	if err != nil || !cfg.DecayEnabled || cfg.HalfLifeDays != 30 {
		t.Fatalf("missing decay settings: enabled=%v days=%v err=%v", cfg.DecayEnabled, cfg.HalfLifeDays, err)
	}
	rejectSettings(t, `"half_life_days":0`, `"half_life_days":-1`, `"decay_enabled":1`)
}

func TestForgettingConfig(t *testing.T) {
	rejectSettings(t,
		`"forgetting_enabled":1`, `"forgetting_threshold":-0.1`, `"forgetting_threshold":0.5`,
		`"forgetting_interval_hours":0`, `"forgetting_interval_hours":-1`,
		`"forgetting_interval_hours":1e-16`, `"forgetting_interval_hours":1e20`,
		`"max_memories":-1`, `"max_memories":1.5`,
	)
}
