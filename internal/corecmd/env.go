// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// envSettings are settings from the environment and an environment file.
type envSettings map[string]string

// get returns the value of key from the environment, then from the file,
// then def.
func (e envSettings) get(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	if v, ok := e[key]; ok {
		return v
	}
	return def
}

// readEnv reads a file of KEY=value lines in the systemd EnvironmentFile
// style: blank lines and lines starting with # are ignored, and a value may
// be wrapped in single or double quotes. A missing file is not an error.
func readEnv(path string) (envSettings, error) {
	env := envSettings{}
	if path == "" {
		return env, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // the operator chooses this path
	if errors.Is(err, fs.ErrNotExist) {
		return env, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("%s:%d: expected KEY=value", path, n)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		env[key] = value
	}
	return env, sc.Err()
}
