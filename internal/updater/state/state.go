// SPDX-License-Identifier: AGPL-3.0-only

// Package state is how far an update of Innkeeper is (ADR-0033, decision 5).
// ik-update writes it, and the agent reads it: both are replaced on the way.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	// Dir has what an update leaves on the server.
	Dir = "/var/lib/innkeeper/update"
	// Log is where the commands of an update write.
	Log = "/var/log/innkeeper-update.log"
	// Unit is the service that runs it.
	Unit = "innkeeper-update.service"
	// Changing is there while an update changes the server: the control plane
	// takes no changes then. systemd removes its folder with the service.
	Changing = "/run/innkeeper-update/changing"
	// Program does it.
	Program = "/usr/libexec/innkeeper/ik-update"

	file = "state.json"
)

// Step is what an update does.
type Step string

// The steps, in their order.
const (
	Look    Step = "look"    // whether it can be done
	Load    Step = "load"    // both versions, and check them
	Install Step = "install" // from here on, the server changes
	Check   Step = "check"   // whether all is well
	Back    Step = "back"    // to the version before
)

// Result is how an update ended.
type Result string

// The results.
const (
	Installed Result = "installed"
	Refused   Result = "refused"   // nothing was changed
	WentBack  Result = "went-back" // the version before runs again
	Broken    Result = "broken"    // somebody has to look
)

// State is an update, the last or the one under way.
type State struct {
	// Version is what is installed, over Before.
	Version string `json:"version"`
	Before  string `json:"before"`
	Step    Step   `json:"step"`
	// Result is empty while it goes on.
	Result Result `json:"result,omitempty"`
	// Problem says why it did not go well, for people.
	Problem   string     `json:"problem,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// Changed reports whether the update has begun to change the server.
func (s State) Changed() bool { return s.Step == Install || s.Step == Check || s.Step == Back }

// Read reads the state from a folder. There is none on a server that was never
// updated this way: ok is false then.
func Read(dir string) (s State, ok bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, file)) //nolint:gosec // the update's own folder
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, false, fmt.Errorf("read the state of the last update: %w", err)
	}
	return s, true, nil
}

// Write keeps the state in a folder, so that a reader sees all of it or what
// was there before, also after the server lost its power.
func Write(dir string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, file+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(append(b, '\n'))
	if err := errors.Join(err, f.Chmod(0o600), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, file))
}

// Connected is what the agent last heard from the control plane: by it one
// knows that both run, and in which versions.
type Connected struct {
	Agent        string    `json:"agent"`
	ControlPlane string    `json:"control_plane"`
	At           time.Time `json:"at"`
}

// ConnectedFile is its name, in the agent's folder.
const ConnectedFile = "connected.json"
