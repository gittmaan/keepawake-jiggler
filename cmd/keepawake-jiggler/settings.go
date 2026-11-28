package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// savedSettings is the part of config that the menu bar app remembers
// between launches, so a login-launched copy comes back the way it was left.
type savedSettings struct {
	IntervalSeconds int      `json:"interval_seconds"`
	Key             string   `json:"key"`
	TargetApps      []string `json:"target_apps"`
	DisplaySleep    bool     `json:"display_sleep"`

	// TargetApp is the single app an earlier version saved. It is still read.
	TargetApp string `json:"target_app,omitempty"`
}

// settingsPath is ~/Library/Application Support/keepawake-jiggler/settings.json
// on macOS.
func settingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "keepawake-jiggler", "settings.json"), nil
}

func loadSettings(path string) (savedSettings, bool) {
	var s savedSettings
	data, err := os.ReadFile(path)
	if err != nil {
		return s, false
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return savedSettings{}, false
	}
	return s, true
}

// storeSettings writes cfg's remembered fields atomically.
func storeSettings(path string, cfg config) error {
	s := savedSettings{
		IntervalSeconds: int(cfg.Interval / time.Second),
		Key:             cfg.Key,
		TargetApps:      cfg.TargetApps,
		DisplaySleep:    cfg.DisplaySleep,
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// applySaved lays saved settings under cfg: a flag the person typed on this
// launch (explicit, keyed by flag name) always wins over what was saved.
func applySaved(cfg config, s savedSettings, explicit map[string]bool) config {
	if !explicit["interval"] && s.IntervalSeconds > 0 {
		cfg.Interval = time.Duration(s.IntervalSeconds) * time.Second
	}
	if !explicit["key"] && s.Key != "" {
		cfg.Key = s.Key
	}
	if !explicit["target-app"] && !explicit["target-pid"] {
		apps := s.TargetApps
		if len(apps) == 0 && s.TargetApp != "" {
			apps = []string{s.TargetApp}
		}
		if len(apps) > 0 {
			cfg.TargetApps = append([]string(nil), apps...)
		}
	}
	if !explicit["display-sleep"] {
		cfg.DisplaySleep = s.DisplaySleep
	}
	return cfg
}
