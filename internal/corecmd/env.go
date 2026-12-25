// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"os"

	"github.com/yacineoualid/innkeeper/internal/envfile"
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

func readEnv(path string) (envSettings, error) {
	settings, err := envfile.Read(path)
	return settings, err
}
