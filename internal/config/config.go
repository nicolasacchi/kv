package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	cliconfig "github.com/nicolasacchi/clicore/config"
)

type Project struct {
	APIKey   string `toml:"api_key"`
	Revision string `toml:"revision,omitempty"`
}

type Config struct {
	DefaultProject string              `toml:"default_project,omitempty"`
	Projects       map[string]*Project `toml:"projects,omitempty"`
}

func configFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "kv", "config.toml"), nil
}

func loadConfigFile() (*Config, error) {
	path, err := configFilePath()
	if err != nil {
		return nil, err
	}
	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func saveConfigFile(cfg *Config) error {
	path, err := configFilePath()
	if err != nil {
		return err
	}
	// Atomic temp+rename (clicore) — replaces the O_TRUNC write so an
	// interrupted encode can't corrupt a config that already holds credentials.
	return cliconfig.SaveTOML(path, cfg)
}

func resolveProject(cfg *Config, projectFlag string) *Project {
	if cfg == nil {
		return nil
	}
	if projectFlag != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[projectFlag]; ok {
			return p
		}
		return nil
	}
	if cfg.DefaultProject != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[cfg.DefaultProject]; ok {
			return p
		}
	}
	return nil
}

// LoadAPIKey resolves the API key from flag > env > config file.
func LoadAPIKey(flagValue, projectFlag string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if v := os.Getenv("KLAVIYO_API_KEY"); v != "" {
		return v, nil
	}
	if v := os.Getenv("KV_API_KEY"); v != "" {
		return v, nil
	}
	cfg, err := loadConfigFile()
	if err == nil {
		if p := resolveProject(cfg, projectFlag); p != nil && p.APIKey != "" {
			return p.APIKey, nil
		}
	}
	return "", fmt.Errorf("API key required: use --api-key flag, KLAVIYO_API_KEY env var, or run 'kv config add'")
}

// LoadRevision resolves the API revision from flag > config file > default.
func LoadRevision(flagValue, projectFlag string) string {
	if flagValue != "" {
		return flagValue
	}
	cfg, err := loadConfigFile()
	if err == nil {
		if p := resolveProject(cfg, projectFlag); p != nil && p.Revision != "" {
			return p.Revision
		}
	}
	return ""
}

func AddProject(name, apiKey, revision string) error {
	cfg, err := loadConfigFile()
	if err != nil {
		cfg = &Config{}
	}
	if cfg.Projects == nil {
		cfg.Projects = make(map[string]*Project)
	}
	cfg.Projects[name] = &Project{
		APIKey:   apiKey,
		Revision: revision,
	}
	if cfg.DefaultProject == "" {
		cfg.DefaultProject = name
	}
	return saveConfigFile(cfg)
}

// loadExistingProject loads the config file and checks that the named project
// exists. Shared by the real write paths and their --dry-run previews so both
// fail identically.
func loadExistingProject(name string) (*Config, error) {
	cfg, err := loadConfigFile()
	if err != nil {
		return nil, fmt.Errorf("no config file found")
	}
	if _, ok := cfg.Projects[name]; !ok {
		return nil, fmt.Errorf("project %q not found", name)
	}
	return cfg, nil
}

// CheckProjectExists returns the error RemoveProject / SetDefaultProject would
// return for an unknown project, without writing anything.
func CheckProjectExists(name string) error {
	_, err := loadExistingProject(name)
	return err
}

func RemoveProject(name string) error {
	cfg, err := loadExistingProject(name)
	if err != nil {
		return err
	}
	delete(cfg.Projects, name)
	if cfg.DefaultProject == name {
		cfg.DefaultProject = ""
		for k := range cfg.Projects {
			cfg.DefaultProject = k
			break
		}
	}
	if len(cfg.Projects) == 0 {
		cfg.Projects = nil
	}
	return saveConfigFile(cfg)
}

func SetDefaultProject(name string) error {
	cfg, err := loadExistingProject(name)
	if err != nil {
		return err
	}
	cfg.DefaultProject = name
	return saveConfigFile(cfg)
}

func ListProjects() (*Config, error) {
	return loadConfigFile()
}

func MaskKey(key string) string {
	if len(key) <= 10 {
		return "***"
	}
	return key[:8] + "***" + key[len(key)-4:]
}
