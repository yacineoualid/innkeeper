// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Service is what one of a project's processes runs (ADR-0025): its
// command, the folder it starts in and its environment. The agent writes
// it to a file that only root reads; systemd opens the file before it
// drops privileges and gives it to the service as its standard input,
// where ik-cage -service reads it. So the command and the environment are
// neither in the unit file, where a line break would start a directive, nor
// on a command line, which other users may read.
type Service struct {
	// Command is the line that the account's shell runs, as a login shell,
	// so that the command sees what the terminal sees.
	Command string `json:"command"`
	// Folder is where the command runs: the home or a folder in it.
	Folder string `json:"folder"`
	// Env is the process's environment, besides HOME, USER, LOGNAME and
	// SHELL; PATH, when set, replaces the cage's.
	Env map[string]string `json:"environment,omitempty"`
}

// line is what the login shell runs: the command, in its folder. The shell
// starts there, but reads the account's profile first, which may go
// elsewhere. The command is on a line of its own, so that the shell gives its
// place to it, as it does to one alone: the signals that stop a service then
// reach it, and not a shell that would end before it.
func (s Service) line() string {
	if s.Folder == "" {
		return s.Command
	}
	return "cd -- '" + strings.ReplaceAll(s.Folder, "'", `'\''`) + "' || exit\n" + s.Command
}

// maxService is the most ReadService reads: two environments of 100
// variables of 32 KiB each, with room for JSON's escapes.
const maxService = 64 << 20

// ReadService reads a Service as Marshal writes it.
func ReadService(r io.Reader) (Service, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxService+1))
	if err != nil {
		return Service{}, fmt.Errorf("cage: read the service: %w", err)
	}
	if len(b) > maxService {
		return Service{}, errors.New("cage: the service is too large")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s Service
	if err := dec.Decode(&s); err != nil {
		return Service{}, fmt.Errorf("cage: the service is not valid: %w", err)
	}
	if strings.TrimSpace(s.Command) == "" {
		return Service{}, errors.New("cage: the service has no command")
	}
	return s, nil
}

// Marshal returns the service as ReadService reads it. The same service
// always gives the same bytes, so that the agent can tell when it changed.
func (s Service) Marshal() []byte {
	b, err := json.Marshal(s) // a struct of strings and a map: always valid
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}
