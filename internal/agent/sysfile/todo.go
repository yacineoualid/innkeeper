// SPDX-License-Identifier: AGPL-3.0-only

package sysfile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// TodoDir is where the agent's Todo is on a server. It is gone after a
// restart, when every service starts with its files as they are.
const TodoDir = "/run/innkeeper/todo"

// Todo is a folder that remembers what is still to be done for files that
// were changed, such as that Apache has to read them. If something fails in
// between, the next try finds the files as they should be: without this, it
// would take that for all being done.
type Todo string

// Add notes that something is to be done, such as "reload-apache". Note it
// before the file is changed.
func (t Todo) Add(whats ...string) error {
	if err := MkdirAll(string(t)); err != nil {
		return err
	}
	for _, what := range whats {
		// The file is empty, so it is whole at once, also if several note the
		// same at the same time.
		f, err := os.OpenFile(filepath.Join(string(t), what), os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // names come from the agent
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}

// Has reports whether something is to be done.
func (t Todo) Has(what string) bool {
	_, err := os.Lstat(filepath.Join(string(t), what))
	return err == nil
}

// Done notes that something was done.
func (t Todo) Done(whats ...string) error {
	for _, what := range whats {
		if err := os.Remove(filepath.Join(string(t), what)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Do does something if it is to be done, and notes that it was. It takes the
// note away first, so that what others add meanwhile stays, and puts it back if
// that fails.
func (t Todo) Do(what string, do func() error) error {
	if !t.Has(what) {
		return nil
	}
	if err := t.Done(what); err != nil {
		return err
	}
	if err := do(); err != nil {
		return errors.Join(err, t.Add(what))
	}
	return nil
}

// Change writes a file if it is not as it should be, and notes before that
// what is to be done then. It reports whether it wrote the file.
func (t Todo) Change(path string, body []byte, mode fs.FileMode, whats ...string) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, body) { //nolint:gosec // paths come from the agent
		return false, nil
	}
	if err := t.Add(whats...); err != nil {
		return false, err
	}
	return true, Write(path, body, mode)
}
