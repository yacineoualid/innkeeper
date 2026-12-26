// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// learner takes messages that somebody moved into Junk or out of it, and has Rspamd
// learn them (ADR-0038, decision 6).
type learner struct {
	known *store
	judge *judge
	// taught counts what each mailbox taught today.
	taught *limits
	most   int
	// peer says who is at the other end; tests have none.
	peer func(net.Conn) (uint32, error)
	log  *slog.Logger
}

func serveLearner(ctx context.Context, ln net.Listener, l *learner) error {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			l.log.Warn("messages to learn from", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(time.Minute))
			answer := "+\n"
			if err := l.take(ctx, c); err != nil {
				l.log.Info("a message is not learned", "error", err)
				if !errors.As(err, new(refusedError)) {
					answer = "-\n"
				}
			}
			_, _ = io.WriteString(c, answer)
		}()
	}
}

// refusedError is about a message that is not to be learned. Dovecot need not
// complain of it.
type refusedError string

func (e refusedError) Error() string { return string(e) }

// maxHead is how much Dovecot may say before the message.
const maxHead = 4096

// question reads what Dovecot says before the message, by its own protocol for
// scripts: a version, what the script's environment is, a line that ends that, and
// the script's arguments up to an empty line. Here these are "spam" or "good", and
// the mailbox.
func question(in *bufio.Reader) (kind, box string, err error) {
	var args []string
	said, size := false, 0
	for n := 0; ; n++ {
		line, err := in.ReadString('\n')
		if err != nil {
			return "", "", fmt.Errorf("Dovecot does not say what it brings: %w", err) //nolint:staticcheck // a name
		}
		if size += len(line); size > maxHead {
			return "", "", errors.New("Dovecot says too much") //nolint:staticcheck // a name
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case n == 0:
			if !strings.HasPrefix(line, "VERSION\tscript\t") {
				return "", "", fmt.Errorf("%q is not how Dovecot begins", line)
			}
		case !said:
			said = line == "-" || line == "noreply"
		case line == "":
			if len(args) != 2 {
				return "", "", fmt.Errorf("Dovecot says %q, which is not what and for whom", args) //nolint:staticcheck // a name
			}
			return args[0], args[1], nil
		default:
			args = append(args, line)
		}
	}
}

func (l *learner) take(ctx context.Context, c net.Conn) error {
	uid, err := l.peer(c)
	if err != nil {
		return err
	}
	in := bufio.NewReader(io.LimitReader(c, most+maxHead))
	// All of it is read before anything is said, or the other side would not hear it.
	defer func() { _, _ = io.Copy(io.Discard, in) }()
	kind, box, err := question(in)
	if err != nil {
		return err
	}
	path := map[string]string{"spam": "/learnspam", "good": "/learnham"}[kind]
	if path == "" {
		return errors.New("it is spam or good")
	}
	v, err := l.known.now()
	if err != nil {
		return err
	}
	if !v.Look {
		return nil // nobody looks for spam here
	}
	// Dovecot is the user of the project's mail when it brings it.
	name, domain, _ := split(box)
	d := v.domains[domain]
	if d == nil || !d.boxes[name] || !v.mailOf(uid, d.Project) {
		return refusedError("this is not the mailbox of whoever brings it")
	}
	var text spool
	defer text.drop()
	if _, err := io.Copy(&text, in); err != nil {
		return err
	}
	if text.over || text.size == 0 {
		return refusedError("it is too large, or empty")
	}
	if !l.taught.take(name+"@"+domain, l.most) {
		return refusedError(fmt.Sprintf("%s has taught %d messages today, which is enough", box, l.most))
	}
	body, err := text.read()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, judgeWithin)
	defer cancel()
	var said struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := l.judge.ask(ctx, path, nil, text.size, body, &said); err != nil {
		return err
	}
	l.log.Info("a message is learned", "mailbox", box, "as", kind)
	return nil
}

// mailOf reports whether a user is the one that has a project's mail.
func (v *view) mailOf(uid uint32, project string) bool {
	for _, p := range v.Projects {
		if p.Name == project {
			id, err := post.UserID(p.UID)
			return err == nil && id == uid
		}
	}
	return false
}

func peerOf(c net.Conn) (uint32, error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("nobody says who asks")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Ucred
	var said error
	if err := raw.Control(func(fd uintptr) { cred, said = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return 0, err
	}
	if said != nil {
		return 0, said
	}
	return cred.Uid, nil
}
