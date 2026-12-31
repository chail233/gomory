package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chail233/gomory/internal/graph"
)

const (
	DefaultConfigPath              = "config.json"
	DefaultTopK                    = 10
	DefaultReinforcementRate       = 0.1
	DefaultHalfLifeDays            = 30
	DefaultForgettingThreshold     = 0.05
	DefaultForgettingIntervalHours = 24
)

var configLoadMu sync.Mutex

var ErrConfigCreated = errors.New("config: created configuration file. Fill in base_url, api_key and model")

type Config struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
	GomoryConfig
}

type GomoryConfig struct {
	TopK                    int     `json:"top_k,omitzero"`
	ReinforcementRate       float64 `json:"reinforcement_rate"`
	DecayEnabled            bool    `json:"decay_enabled"`
	HalfLifeDays            float64 `json:"half_life_days,omitzero"`
	ForgettingEnabled       bool    `json:"forgetting_enabled"`
	ForgettingThreshold     float64 `json:"forgetting_threshold"`
	ForgettingIntervalHours float64 `json:"forgetting_interval_hours,omitzero"`
	MaxMemories             int     `json:"max_memories"`
}

// DefaultGomoryConfig returns the memory defaults used for file-based startup.
func DefaultGomoryConfig() GomoryConfig {
	return GomoryConfig{
		TopK:                    DefaultTopK,
		ReinforcementRate:       DefaultReinforcementRate,
		DecayEnabled:            true,
		HalfLifeDays:            DefaultHalfLifeDays,
		ForgettingEnabled:       true,
		ForgettingThreshold:     DefaultForgettingThreshold,
		ForgettingIntervalHours: DefaultForgettingIntervalHours,
	}
}

func (c GomoryConfig) halfLifeSeconds() float64 {
	if !c.DecayEnabled {
		return 0
	}
	return c.HalfLifeDays * 86400
}

func (c GomoryConfig) forgettingInterval() time.Duration {
	ns := c.ForgettingIntervalHours * float64(time.Hour)
	if math.IsNaN(ns) || ns < 1 || ns >= 1<<63 {
		return 0
	}
	return time.Duration(ns)
}

func loadConfig(configPath string) (Config, error) {
	configLoadMu.Lock()
	defer configLoadMu.Unlock()

	configByte, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		err = createEmptyConfig(configPath)
		if err == nil {
			return Config{}, ErrConfigCreated
		}
		if errors.Is(err, os.ErrExist) {
			configByte, err = os.ReadFile(configPath)
		}
	}
	if err != nil {
		return Config{}, err
	}

	config := Config{GomoryConfig: DefaultGomoryConfig()}
	if err := json.Unmarshal(configByte, &config); err != nil {
		return Config{}, err
	}
	if config.BaseURL == "" {
		return config, errors.New("config: base URL is required")
	}
	if config.APIKey == "" {
		return config, errors.New("config: API key is required")
	}
	if config.Model == "" {
		return config, errors.New("config: model is required")
	}
	return config, config.GomoryConfig.validate()
}

func (c GomoryConfig) validate() error {
	if c.TopK <= 0 {
		return errors.New("config: top_k must be a positive integer")
	}
	if math.IsNaN(c.ReinforcementRate) || c.ReinforcementRate < 0 || c.ReinforcementRate > 1 {
		return errors.New("config: reinforcement_rate must be between 0 and 1")
	}
	if math.IsNaN(c.HalfLifeDays) || c.HalfLifeDays <= 0 || math.IsInf(c.HalfLifeDays*86400, 0) {
		return errors.New("config: half_life_days must be positive and finite in seconds")
	}
	if math.IsNaN(c.ForgettingThreshold) || c.ForgettingThreshold < 0 || c.ForgettingThreshold >= graph.DefaultWeight {
		return errors.New("config: forgetting_threshold must be in [0, 0.5)")
	}
	if c.forgettingInterval() == 0 {
		return errors.New("config: forgetting_interval_hours must be a positive, representable duration")
	}
	if c.MaxMemories < 0 {
		return errors.New("config: max_memories must be a non-negative integer")
	}
	return nil
}

func createEmptyConfig(configPath string) error {
	configByte, err := json.Marshal(Config{GomoryConfig: DefaultGomoryConfig()}, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(configByte, '\n'))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(configPath))
	}
	return nil
}
