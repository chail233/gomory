package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

const DefaultConfigPath = "config.json"

var configLoadMu sync.Mutex

var ErrConfigCreated = errors.New("config: created configuration file. Fill in base_url, api_key and model")

type Config struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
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

	var config Config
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
	return config, nil
}

func createEmptyConfig(configPath string) error {
	configByte, err := json.Marshal(Config{}, jsontext.WithIndent("  "))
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
