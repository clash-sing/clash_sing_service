package interval

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	clientConfigDefault = "helper.json"
)

type Config struct {
	dir string `json:"-"`

	Execute           string `json:"execute"`
	Config            string `json:"config"`
	HelperName        string `json:"helperName"`
	HelperDisplayName string `json:"helperDisplayName"`
	HelperDescription string `json:"helperDescription"`
	Port              int    `json:"port"`
}

func getDir() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return "", err
	}
	return filepath.Dir(exePath), nil
}

func getConfigPath() (string, error) {
	dir, err := getDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "helper.json"), nil
}

func (c *Config) setDir(dir string) {
	c.dir = dir
}
func (c Config) GetDir() string {
	return c.dir
}
func (c *Config) CheckAndSet() error {
	if c == nil {
		return errors.New("config is nil")
	}
	c.HelperName = strings.TrimSpace(c.HelperName)
	c.HelperDisplayName = strings.TrimSpace(c.HelperDisplayName)
	c.HelperDescription = strings.TrimSpace(c.HelperDescription)
	if c.Execute == "" || !filepath.IsAbs(c.Execute) {
		return errors.New("execute unset or not absolute")
	}
	if c.Config == "" || !filepath.IsAbs(c.Config) {
		return errors.New("config unset or not absolute")
	}
	if c.HelperName == "" {
		return errors.New("helper name not set")
	}
	if c.HelperDisplayName == "" {
		return errors.New("helper display name not set")
	}
	if c.HelperDescription == "" {
		return errors.New("helper description not set")
	}
	return nil
}

func ReadConfig() (*Config, error) {
	configPath, err := getConfigPath()
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	var config Config
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, err
	}
	if err := config.CheckAndSet(); err != nil {
		return nil, err
	}
	config.setDir(filepath.Dir(configPath))
	return &config, nil
}

func SaveConfig(config *Config) error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	if err := config.CheckAndSet(); err != nil {
		return err
	}
	body, err := json.Marshal(config)
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, body, 0644)
}

func IsRunningByAPI() bool {
	config, err := ReadConfig()
	if err != nil {
		return false
	}
	if config.Port == 0 {
		return false
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d", config.Port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func ShutdownByAPI() error {
	config, err := ReadConfig()
	if err != nil {
		return err
	}
	if config.Port == 0 {
		return errors.New("port unset")
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/shutdown", config.Port))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("code: %d", resp.StatusCode)
	}
	return nil
}
