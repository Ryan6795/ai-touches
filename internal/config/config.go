// Package config loads and checks config.json.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ai-touch-tracker/internal/models"
	"ai-touch-tracker/internal/rules"
)

// Load reads the config file. A missing file is an empty config; for older
// setups, a sources.json list beside it still supplies the sources.
func Load(file string) (models.Config, error) {
	var c models.Config
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		legacy, lerr := os.ReadFile(filepath.Join(filepath.Dir(file), "sources.json"))
		if lerr != nil {
			return c, nil
		}
		if err := json.Unmarshal(legacy, &c.Sources); err != nil {
			return c, fmt.Errorf("sources.json: %v", err)
		}
		return c, Check(c)
	} else if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // catch typos like "path" for "paths"
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %v", file, err)
	}
	if err := Check(c); err != nil {
		return c, fmt.Errorf("%s: %v", file, err)
	}
	return c, nil
}

// Check reports the first problem in c, naming where it is.
func Check(c models.Config) error {
	if c.SyncInterval != "" {
		if _, err := time.ParseDuration(c.SyncInterval); err != nil {
			return fmt.Errorf("syncInterval: %v", err)
		}
	}
	for i, s := range c.Sources {
		switch {
		case s.Name == "":
			return fmt.Errorf("sources[%d]: needs a name", i)
		case (s.SSH == "") == (s.Path == ""):
			return fmt.Errorf("source %q: give exactly one of ssh or path", s.Name)
		}
	}
	if _, err := rules.Compile(c.Rules); err != nil {
		return err
	}
	for i, r := range c.Commands {
		where := fmt.Sprintf("commands[%d]", i)
		switch {
		case strings.TrimSpace(r.Command) == "":
			return fmt.Errorf("%s: command is empty", where)
		case r.Action == "":
			return fmt.Errorf("%s (%s): action is empty", where, r.Command)
		}
		switch r.Args {
		case "", "all", "first", "last", "cwd":
		default:
			return fmt.Errorf("%s (%s): args must be all, first, last or cwd", where, r.Command)
		}
	}
	return nil
}
