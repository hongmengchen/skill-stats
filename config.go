package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type Preferences struct {
	Codex, Claude, Antigravity, Theme string
	Projects, Repositories, Magpie    string
}

func settingsFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "hmck", "skill-stats", "settings.json"), err
}

func (t *Tracker) LoadSettings(cx, cc string) (Preferences, error) {
	file, err := settingsFile()
	var p Preferences
	if err != nil {
		return p, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		p = Preferences{Codex: cx, Claude: cc, Theme: "system"}
		if cx != "" || cc != "" {
			if err := store(file, p, true); err != nil {
				if errors.Is(err, os.ErrExist) {
					return t.LoadSettings("", "")
				}
				return p, err
			}
		}
		return p, nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(data, &p)
	return p, err
}

func (t *Tracker) SaveSettings(p Preferences) error {
	file, err := settingsFile()
	if err != nil {
		return err
	}
	return store(file, p, false)
}

// Commit a complete snapshot. Migration may only create, never overwrite.
func store(file string, p Preferences, initial bool) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(p)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if initial {
		return os.Link(tmp.Name(), file)
	}
	return os.Rename(tmp.Name(), file)
}
