// SPDX-License-Identifier: AGPL-3.0-only

package sysfile

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestTodo(t *testing.T) {
	root := t.TempDir()
	todo, f := Todo(filepath.Join(root, "run/todo")), filepath.Join(root, "etc/a.conf")
	if todo.Has("reload") || todo.Done("reload") != nil {
		t.Error("something is to be done from the start")
	}
	if c, err := todo.Change(f, []byte("one"), 0o640, "reload", "restart"); err != nil || !c || !todo.Has("reload") || !todo.Has("restart") {
		t.Errorf("a new file: %t, %v", c, err)
	}
	if err := todo.Done("reload", "restart"); err != nil || todo.Has("reload") || todo.Has("restart") {
		t.Errorf("done: %v", err)
	}
	if c, err := todo.Change(f, []byte("one"), 0o640, "reload"); err != nil || c || todo.Has("reload") {
		t.Errorf("the same file: %t, %v", c, err)
	}
	// It is noted before the file is written: a folder is in the way here.
	if c, err := todo.Change(root, []byte("one"), 0o640, "reload"); err == nil || !c || !todo.Has("reload") {
		t.Errorf("a file that cannot be written: %t, %v", c, err)
	}

	n, busy := 0, errors.New("busy")
	do := func(err error) error { return todo.Do("reload", func() error { n++; return err }) }
	if err := do(busy); !errors.Is(err, busy) || n != 1 || !todo.Has("reload") {
		t.Errorf("one that fails: %v, %d", err, n)
	}
	for range 2 {
		if err := do(nil); err != nil || n != 2 || todo.Has("reload") {
			t.Errorf("one that does not: %v, %d", err, n)
		}
	}
	// What is added while it is done stays.
	if err := todo.Add("reload"); err != nil {
		t.Fatal(err)
	}
	if err := todo.Do("reload", func() error { return todo.Add("reload") }); err != nil || !todo.Has("reload") {
		t.Errorf("a change meanwhile is lost: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Todo(filepath.Join(root, "file")).Add("x"); err == nil {
		t.Error("a note that cannot be made is lost")
	}
}

// TestTodoTogether: container apps are looked at side by side, and note the
// same things.
func TestTodoTogether(t *testing.T) {
	todo := Todo(filepath.Join(t.TempDir(), "run/todo"))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				if err := todo.Add("reload"); err != nil {
					t.Error(err)
				}
				if err := todo.Do("reload", func() error { return nil }); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}
