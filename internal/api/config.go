package api

import (
	"encoding/json/v2"
	"errors"
	"os"
)

type Config struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}

func LoadConfig() (Config, error) {
	config := Config{}
	config.BaseURL = os.Getenv("BASE_URL")
	config.APIKey = os.Getenv("API_KEY")
	config.Model = os.Getenv("MODEL")
	var configStore Config
	configByte, err := os.ReadFile("config.json")
	if errors.Is(err, os.ErrNotExist) {
		configByte = nil
	} else if err != nil {
		return config, err
	}
	if configByte != nil {
		err = json.Unmarshal(configByte, &configStore)
		if err != nil {
			return config, err
		}
		config.BaseURL = configStore.BaseURL
		config.APIKey = configStore.APIKey
		config.Model = configStore.Model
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
