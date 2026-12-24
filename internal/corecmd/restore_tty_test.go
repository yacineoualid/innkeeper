// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"context"
	"errors"
	"os"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// terminal opens a pseudo-terminal: what a person has, and what a program has.
func terminal(t *testing.T) (person, tty *os.File) {
	t.Helper()
	person, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminals here")
	}
	t.Cleanup(func() { _ = person.Close() })
	fd := int(person.Fd()) //nolint:gosec // a file's number
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0) //nolint:gosec // a number
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return person, tty
}

func TestAskOn(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		person, tty := terminal(t)
		echo := func() bool {
			s, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS) //nolint:gosec // a file's number
			if err != nil {
				t.Fatal(err)
			}
			return s.Lflag&unix.ECHO != 0
		}
		if _, err := person.WriteString("a word\nmore\n"); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"a word", "more"} {
			if got, err := askOn(t.Context(), tty, "What", hidden); err != nil || got != want || !echo() {
				t.Errorf("hidden %t: %q, %v", hidden, got, err)
			}
		}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if _, err := askOn(ctx, tty, "What", hidden); !errors.Is(err, context.Canceled) || !echo() {
			t.Errorf("hidden %t, stopped: %v", hidden, err)
		}
	}
}
