// SPDX-License-Identifier: AGPL-3.0-only

// Package sysfile makes files and folders of the server's own, such as a
// service's settings, with the modes asked for. The agent's service runs
// with UMask=0077, under which Go's functions would leave them to root
// alone, and the services that need them could not read them.
package sysfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// MkdirAll makes a folder and its missing parents, each 0755. It leaves
// folders that are there as they are.
func MkdirAll(dir string) error {
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := MkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // the server's own folders are world-readable
		if fi, serr := os.Stat(dir); errors.Is(err, fs.ErrExist) && serr == nil && fi.IsDir() {
			return nil // another made it meanwhile
		}
		return err
	}
	return os.Chmod(dir, 0o755) //nolint:gosec // as above
}

// Write replaces a file through a temporary one beside it, making its
// folder if it is missing.
func Write(path string, body []byte, mode fs.FileMode) error {
	if err := MkdirAll(filepath.Dir(path)); err != nil {
		return err
	}
	tmp := path + ".innkeeper-new"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
