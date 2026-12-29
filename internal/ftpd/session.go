// SPDX-License-Identifier: AGPL-3.0-only

package ftpd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
)

const (
	// askPatience is how long the agent has for a sign-in: it may have to wait for a disk.
	askPatience = 30 * time.Second
	// newsEvery is how often the agent hears what somebody is doing.
	newsEvery = 2 * time.Second
	// maxAnswer is more than the longest answer of the agent's.
	maxAnswer = 16 << 10
)

// session is somebody who is signed in. The agent ends it by closing its connection, and
// ends the sftp-server when we close ours.
type session struct {
	files *files
	agent *net.UnixConn
	once  sync.Once
	over  chan struct{}
}

// signIn asks the agent, and connects to the sftp-server that it starts.
func signIn(socket string, t ftp.Task, log *slog.Logger) (_ *session, err error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = c.Close()
		}
	}()
	if err := c.SetDeadline(time.Now().Add(askPatience)); err != nil {
		return nil, err
	}
	b, err := json.Marshal(t) //nolint:gosec // for the agent, which checks the password
	if err != nil {
		return nil, err
	}
	if _, err := c.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	answer, ends, err := readAnswer(c)
	if err != nil {
		return nil, err
	}
	closeEnds := func() {
		for _, f := range ends {
			_ = f.Close()
		}
	}
	if answer.Problem != "" {
		closeEnds()
		return nil, problem(answer.Problem)
	}
	if len(ends) != 2 || answer.Folder == "" {
		closeEnds()
		return nil, fmt.Errorf("the agent's answer has %d files", len(ends))
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		closeEnds()
		return nil, err
	}
	client, err := sftp.NewClientPipe(ends[1], ends[0])
	if err != nil {
		closeEnds()
		return nil, fmt.Errorf("talk to sftp-server: %w", err)
	}
	s := &session{agent: c, over: make(chan struct{})}
	s.files = &files{c: client, base: answer.Folder, readOnly: answer.ReadOnly, log: log}
	return s, nil
}

// readAnswer reads a line, and the open files that come with it.
func readAnswer(c *net.UnixConn) (a ftp.Answer, ends []*os.File, err error) {
	defer func() {
		if err != nil {
			for _, f := range ends {
				_ = f.Close()
			}
			ends = nil
		}
	}()
	var line []byte
	for {
		b, oob := make([]byte, 4096), make([]byte, unix.CmsgSpace(4*4))
		n, oobn, _, _, err := c.ReadMsgUnix(b, oob)
		if oobn > 0 {
			got, err := openFiles(oob[:oobn])
			ends = append(ends, got...)
			if err != nil {
				return a, ends, err
			}
		}
		if err != nil {
			return a, ends, err
		}
		if n == 0 {
			return a, ends, io.ErrUnexpectedEOF
		}
		line = append(line, b[:n]...)
		if line[len(line)-1] == '\n' {
			return a, ends, json.Unmarshal(line, &a)
		}
		if len(line) > maxAnswer {
			return a, ends, errors.New("the agent's answer is too long")
		}
	}
}

func openFiles(oob []byte) (out []*os.File, err error) {
	list, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		fds, err := unix.ParseUnixRights(&m)
		if err != nil {
			return out, err
		}
		for _, fd := range fds {
			unix.CloseOnExec(fd)
			// The ends of pipes, which wait without a thread each.
			if err := unix.SetNonblock(fd, true); err != nil {
				return out, err
			}
			out = append(out, os.NewFile(uintptr(fd), "sftp-server")) //nolint:gosec // the kernel's own number
		}
	}
	return out, nil
}

// follow tells the agent what somebody is doing, until one of both ends it.
func (s *session) follow(end func()) {
	go func() {
		// The agent says nothing more. It hangs up when the session is to end.
		_, _ = io.Copy(io.Discard, s.agent)
		s.close()
		end()
	}()
	t := time.NewTicker(newsEvery)
	defer t.Stop()
	var last ftp.News
	for {
		select {
		case <-s.over:
			return
		case <-t.C:
		}
		now := s.files.doing()
		if now == last {
			continue
		}
		last = now
		b, err := json.Marshal(now)
		if err == nil {
			_ = s.agent.SetWriteDeadline(time.Now().Add(askPatience))
			_, err = s.agent.Write(append(b, '\n'))
		}
		if err != nil {
			s.close()
			end()
			return
		}
	}
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.over)
		// The agent stops the sftp-server, which a stuck one would not do by itself.
		_ = s.agent.Close()
		_ = s.files.c.Close()
	})
}

func readSettings(name string) (s ftp.Settings, err error) {
	b, err := os.ReadFile(name) //nolint:gosec // the agent's
	if err != nil {
		return s, fmt.Errorf("read the settings: %w", err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("read the settings: %w", err)
	}
	return s, nil
}
