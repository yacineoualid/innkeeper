// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureTool(t *testing.T) {
	const program = "#!/usr/bin/env php\n<?php the program"
	served, asked := program, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		if served == "" {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(served))
	}))
	defer srv.Close()
	root := t.TempDir()
	m := &Manager{Root: root, tools: map[string]pinned{WPCLI: {url: srv.URL + "/wp-cli.phar", sum: sumOf([]byte(program))}}}
	file := filepath.Join(root, WPCLI)

	// What is not the pinned release is not put in place.
	served = "something else"
	if err := m.EnsureTool(t.Context(), WPCLI); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("another file: %v", err)
	}
	served = ""
	if err := m.EnsureTool(t.Context(), WPCLI); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("no file: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a file that was refused is there")
	}

	served, asked = program, 0
	for range 2 { // downloaded once
		if err := m.EnsureTool(t.Context(), WPCLI); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	fi, statErr := os.Stat(file)
	if err != nil || statErr != nil || string(b) != program || fi.Mode().Perm() != 0o644 || asked != 1 {
		t.Errorf("%q, %v, %v, asked %d times", b, err, statErr, asked)
	}
	// A damaged one is replaced.
	if err := os.WriteFile(file, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureTool(t.Context(), WPCLI); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != program {
		t.Errorf("after the damage: %q, %v", b, err)
	}
	if err := m.EnsureTool(t.Context(), "/usr/bin/php"); err == nil {
		t.Error("something else was put in place")
	}
}

// TestPinnedTools: each is fetched over HTTPS and has a whole checksum.
func TestPinnedTools(t *testing.T) {
	for path, p := range tools {
		if !strings.HasPrefix(p.url, "https://") || len(p.sum) != 64 || !strings.HasPrefix(path, Dir+"/") {
			t.Errorf("%s: %+v", path, p)
		}
	}
}
