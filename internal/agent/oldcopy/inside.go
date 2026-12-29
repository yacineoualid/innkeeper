// SPDX-License-Identifier: AGPL-3.0-only

// Package oldcopy brings the files of a home and the messages of a mailbox from an old
// server here, with rsync (ADR-0063, decisions 13 to 16).
//
// rsync writes them as the project, in its cage, or as the user of the project's mail, in
// a sandbox. What comes was made by strangers, and rsync has had holes through which the
// sending side writes elsewhere. In there, that is the project's own problem. It has
// neither the key for the old server nor the connection: what rsync takes for ssh is this
// program, which passes the bytes on to the agent. The agent asks the old server for one
// folder, whatever comes from in here.
package oldcopy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/agent/mailfetch"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// Verb is the word by which the agent's own program does this.
const (
	program = "/usr/bin/innkeeperd"
	Verb    = "old-copy"
	// old is what rsync calls the other server.
	old = "old"
)

// Command is the agent's command to bring files into the project's home, and MailCommand
// that for a mailbox, as the user with this number. Both get a Task and then what comes
// from the old server on their input, and send what goes there to their output.
func Command() []string { return []string{program, Verb, "files"} }

// MailCommand see Command.
func MailCommand(uid uint32) []string {
	return []string{program, Verb, "mail", fmt.Sprint(uid)}
}

// TidyCommand is the agent's command for Tidy. The settings of sites are read if they name
// one of these users of databases.
func TidyCommand(from, here string, users ...string) []string {
	return append([]string{program, Verb, "tidy", from, here}, users...)
}

// RenameCommand is the agent's command for Rename, with the project's home. It gets a
// Renaming on its input.
func RenameCommand(here string) []string { return []string{program, Verb, "rename", here} }

// Task is what is to be brought.
type Task struct {
	// From is the folder on the old server, and To the one here that becomes the same.
	// Only the agent has a say about From: Send is told of it, and not the program.
	From string `json:"-"`
	To   string `json:"to"`
	// Rules are for what does not come along, and stays as it is here.
	Rules []string `json:"rules"`
	// Mail says that it is a mailbox: files alone, which nobody else reads.
	Mail bool `json:"mail,omitempty"`
}

// partial is the folder for a file that has not come as a whole.
const partial = ".innkeeper-partial"

// args are rsync's.
func (t Task) args(door string) []string {
	args := []string{
		"--recursive", "--times", "--perms", "--hard-links", "--delete-delay", "--partial-dir=" + partial, "--blocking-io", "--no-motd",
		fmt.Sprintf("--timeout=%d", oldserver.SenderTimeout),
	}
	if t.Mail {
		args = append(args, "--chmod=D0700,F0600")
	} else {
		args = append(args, "--links", "--chmod=ugo-s,Du+rwx,Fu+rw")
	}
	for _, r := range t.Rules {
		args = append(args, "--filter="+r)
	}
	return append(args, "--rsh="+door, "--", old+":/", strings.TrimSuffix(t.To, "/")+"/")
}

// Exclude is the rule for a path that does not come along, from the folder. If it is not
// plain, * stands for any name in it.
func Exclude(name string, plain bool) string {
	if plain && strings.ContainsAny(name, "*?[") {
		// Only in a rule that has one of these is a backslash something else than itself.
		name = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(name)
	}
	return "- /" + name
}

// MailRules let through what a mailbox in the form of Maildir has, and nothing else.
func MailRules() []string {
	var out []string
	for _, dir := range []string{"/", "/.*/"} {
		if dir != "/" {
			out = append(out, "+ "+dir)
		}
		for _, n := range []string{"cur/", "cur/*", "new/", "new/*", "subscriptions", "maildirfolder", "dovecot-uidlist", "dovecot-uidvalidity", "dovecot-uidvalidity.*", "dovecot-keywords"} {
			out = append(out, "+ "+dir+n)
		}
	}
	return append(out, "- *")
}

const maxTask = 4 << 20

// Main runs what Command, MailCommand, TidyCommand and RenameCommand return, and what rsync
// takes for
// ssh. status is the program's.
func Main(args []string, in, out *os.File) (status int, err error) {
	switch {
	case len(args) == 1 && args[0] == "files":
		return receive(in, out)
	case len(args) == 2 && args[0] == "mail":
		if err := mailfetch.Become(args[1]); err != nil {
			return 1, err
		}
		return receive(in, out)
	case len(args) >= 3 && args[0] == "tidy":
		return 0, tidy(out, args[1], args[2], args[3:])
	case len(args) == 2 && args[0] == "rename":
		var r Renaming
		if err := json.NewDecoder(in).Decode(&r); err != nil {
			return 1, err
		}
		return 0, Rename(args[1], r)
	case len(args) > 2 && args[0] == "door":
		return 0, door(args[1:])
	}
	return 1, errors.New("the agent runs this")
}

// readLine reads up to the end of a line, and no further: the rest is for others.
func readLine(in io.Reader, most int) ([]byte, error) {
	var out []byte
	for b := make([]byte, 1); ; {
		if _, err := io.ReadFull(in, b); err != nil {
			return nil, err
		}
		if b[0] == '\n' {
			return out, nil
		}
		if len(out) == most {
			return nil, errors.New("a line is too long")
		}
		out = append(out, b[0])
	}
}

// receive runs rsync's receiving side. Its door gets our input and output.
func receive(in, out *os.File) (int, error) {
	line, err := readLine(in, maxTask)
	if err != nil {
		return 1, err
	}
	var t Task
	if err := json.Unmarshal(line, &t); err != nil {
		return 1, err
	}
	syscall.Umask(0)
	self, err := os.Executable()
	if err != nil {
		return 1, err
	}
	cmd := exec.Command("rsync", t.args(self+" "+Verb+" door")...) //nolint:gosec,noctx // the agent's own rules; it ends with its unit
	cmd.ExtraFiles = []*os.File{in, out}                           // 3 and 4, which rsync leaves alone
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode(), nil // it said what is wrong
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

// door is what rsync takes for ssh. It says what rsync wants to run on the other side, and
// passes bytes on.
func door(args []string) error {
	in, out := os.NewFile(3, "in"), os.NewFile(4, "out")
	if in == nil || out == nil {
		return errors.New("there is no way out")
	}
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if _, err := out.Write(append(b, '\n')); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(out, os.Stdin)
		_ = out.Close()
	}()
	_, err = io.Copy(os.Stdout, in)
	return err
}
