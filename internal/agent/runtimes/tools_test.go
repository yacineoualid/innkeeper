// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"encoding/base64"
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
		if !strings.HasPrefix(p.url, "https://") || len(p.sum) != 64 || !strings.HasPrefix(path, "/opt/innkeeper/") {
			t.Errorf("%s: %+v", path, p)
		}
	}
}

// TestEnsurePackedTool checks a program that comes compressed: both what is
// downloaded and what is in it must be the pinned ones.
func TestEnsurePackedTool(t *testing.T) {
	// "#!/bin/sh\n" from bzip2.
	packed, err := base64.StdEncoding.DecodeString("QlpoOTFBWSZTWa3Pb7UAAAFRgAAQKACQYQgAIAAxBkxBAxMiGhqODxdyRThQkK3Pb7U=")
	if err != nil {
		t.Fatal(err)
	}
	const program = "#!/bin/sh\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(packed) }))
	defer srv.Close()
	good := pinned{url: srv.URL, packed: sumOf(packed), sum: sumOf([]byte(program)), mode: 0o755}
	for name, tc := range map[string]struct {
		change func(*pinned)
		ok     bool
	}{
		"pinned":            {func(*pinned) {}, true},
		"another download":  {func(p *pinned) { p.packed = sumOf(nil) }, false},
		"another program":   {func(p *pinned) { p.sum = sumOf(nil) }, false},
		"another processor": {func(p *pinned) { p.url = "" }, false},
		"not compressed":    {func(p *pinned) { p.packed = "" }, false},
	} {
		from := good
		tc.change(&from)
		m := &Manager{Root: t.TempDir(), tools: map[string]pinned{Restic: from}}
		err := m.EnsureTool(t.Context(), Restic)
		fi, statErr := os.Stat(filepath.Join(m.Root, Restic))
		if (err == nil) != tc.ok || (statErr == nil) != tc.ok || tc.ok && fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v, %v", name, err, statErr)
		}
	}
	for arch, p := range resticBuilds {
		if !strings.HasSuffix(p.url, "_linux_"+arch+".bz2") || len(p.sum) != 64 || len(p.packed) != 64 {
			t.Errorf("%s: %+v", arch, p)
		}
	}
}
