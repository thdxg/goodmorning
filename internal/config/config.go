// Package config loads gm's YAML config from ~/.config/goodmorning/,
// creating a commented default on first run.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Config is the top-level gm configuration.
type Config struct {
	Music Music `yaml:"music"`
}

// Music configures the study-music routine.
type Music struct {
	// Channels to shuffle tracks from: full YouTube channel URLs or bare
	// @handles.
	Channels []string `yaml:"channels"`
}

const defaultConfig = `# gm — morning routine config

music:
  # YouTube channels to shuffle study music from.
  # Full channel URLs or bare @handles both work.
  channels:
    - https://www.youtube.com/@safeplaceinhere
`

// Path returns the config file location, honoring XDG_CONFIG_HOME and
// defaulting to ~/.config/goodmorning/config.yaml.
func Path() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "goodmorning", "config.yaml"), nil
}

// Load reads the config, writing the default file first if none exists.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return Config{}, err
		}
		if err := os.WriteFile(path, []byte(defaultConfig), 0o644); err != nil {
			return Config{}, err
		}
		data = []byte(defaultConfig)
	} else if err != nil {
		return Config{}, err
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(c.Music.Channels) == 0 {
		return Config{}, fmt.Errorf("%s: music.channels is empty", path)
	}
	return c, nil
}
