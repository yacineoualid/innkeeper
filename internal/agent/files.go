// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// The file manager's work on the server (ADR-0024, decision 6): the agent
// never touches an account's files as root. It runs OpenSSH's sftp-server
// as the account, in its cage and its slice, and is only an SFTP client to
// it, so the kernel checks the account's own permissions and quota, and
// links resolve in the account's own view.

const (
	// maxFileSessions is how many sftp-servers a server runs at once.
	maxFileSessions = 32
	// maxWriteSize is the largest file one write puts in place.
	maxWriteSize = 4 << 30
)

var (
	// fileSessionIdle closes a session unused for that long, and
	// maxListAnswer bounds the entries of one listing, under the answer's
	// 1 MiB. Tests shorten them.
	fileSessionIdle = 5 * time.Minute
	maxListAnswer   = 900 << 10
)

// fileSession is an sftp-server of one account, for one client.
type fileSession struct {
	client   *sftp.Client
	stop     func()
	lastUsed time.Time
	inUse    int
}

// files answers the control plane's file requests.
type files struct {
	// objects returns the node's desired objects of a kind.
	objects func(kind string) []*agentv1.DesiredObject
	// start runs an account's sftp-server and connects to it; tests
	// replace it.
	start func(name string, uid uint32, unit string) (*sftp.Client, func(), error)
	// home is an account's home; tests replace it.
	home func(name string) string
	now  func() time.Time
	log  *slog.Logger
	// own looks for files and packs folders; nil for neither.
	own *ownFiles

	mu       sync.Mutex
	sessions map[string]*fileSession
	sweeper  sync.Once
}

func newFiles(sd Systemd, log *slog.Logger) *files {
	return &files{
		start:    func(_ string, uid uint32, unit string) (*sftp.Client, func(), error) { return startSFTP(sd, uid, unit) },
		home:     account.Home,
		now:      time.Now,
		log:      log,
		own:      newOwnFiles(sd, log),
		sessions: map[string]*fileSession{},
	}
}

// startSFTP runs OpenSSH's sftp-server as the account, in its cage, and
// connects to it over its standard input and output.
func startSFTP(sd Systemd, uid uint32, unit string) (*sftp.Client, func(), error) {
	sh := inCage(sd, uid, unit, "TERM=dumb", "--", cage.SFTPServer())
	in, err := sh.cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := sh.cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := sh.cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start sftp-server: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = sh.cmd.Wait()
		close(exited)
	}()
	stop := func() {
		_ = in.Close() // sftp-server ends with its input
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			_ = sh.cmd.Process.Kill()
			<-exited
		}
		sh.stop()
	}
	client, err := sftp.NewClientPipe(out, in)
	if err != nil {
		stop()
		return nil, nil, fmt.Errorf("talk to sftp-server: %w", err)
	}
	// Stop sftp-server first: the client's Close waits for its output to
	// end, which a stuck server would never do.
	return client, func() {
		stop()
		_ = client.Close()
	}, nil
}

// hasAccount reports whether the node's desired state has the account.
func (f *files) hasAccount(name string, uid uint32) bool {
	if f.objects == nil {
		return false
	}
	for _, o := range f.objects(account.Kind) {
		a := o.GetAccount()
		if !o.GetDeleted() && a.GetName() == name && a.GetUid() == uid {
			return true
		}
	}
	return false
}

var errNoSession = errors.New("this server has as many file sessions open as it runs; try again in a few minutes")

// session returns the account's session for a client, starting one if
// needed, and the function that hands it back.
func (f *files) session(name string, uid uint32, client string) (*fileSession, func(), error) {
	key := name + "\x00" + client
	f.mu.Lock()
	s, ok := f.sessions[key]
	if ok {
		s.inUse++
		f.mu.Unlock()
		return s, f.release(s), nil
	}
	full := len(f.sessions) >= maxFileSessions
	f.mu.Unlock()
	if full {
		f.sweep()
		f.mu.Lock()
		full = len(f.sessions) >= maxFileSessions
		f.mu.Unlock()
		if full {
			return nil, nil, errNoSession
		}
	}
	c, stop, err := f.start(name, uid, "innkeeper-files-"+randomHex(6))
	if err != nil {
		return nil, nil, err
	}
	f.sweeper.Do(func() { go f.sweepEvery(time.Minute) })
	f.mu.Lock()
	if other, ok := f.sessions[key]; ok {
		// Another request started one meanwhile: use it.
		other.inUse++
		f.mu.Unlock()
		stop()
		return other, f.release(other), nil
	}
	s = &fileSession{client: c, stop: stop, lastUsed: f.now(), inUse: 1}
	f.sessions[key] = s
	f.mu.Unlock()
	return s, f.release(s), nil
}

func (f *files) release(s *fileSession) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			s.inUse--
			s.lastUsed = f.now()
			f.mu.Unlock()
		})
	}
}

// drop ends a session whose sftp-server went away.
func (f *files) drop(s *fileSession) {
	f.mu.Lock()
	for k, v := range f.sessions {
		if v == s {
			delete(f.sessions, k)
		}
	}
	f.mu.Unlock()
	s.stop()
}

// sweep ends the sessions unused for fileSessionIdle.
func (f *files) sweep() {
	var idle []*fileSession
	f.mu.Lock()
	for k, s := range f.sessions {
		if s.inUse == 0 && f.now().Sub(s.lastUsed) >= fileSessionIdle {
			idle = append(idle, s)
			delete(f.sessions, k)
		}
	}
	f.mu.Unlock()
	for _, s := range idle {
		s.stop()
	}
}

func (f *files) sweepEvery(d time.Duration) {
	for range time.Tick(d) {
		f.sweep()
	}
}

// within checks that p is an absolute, clean path in the home, and returns
// it.
func within(home, p string) (string, error) {
	if p == "" || !path.IsAbs(p) || path.Clean(p) != p || strings.ContainsRune(p, 0) {
		return "", errors.New("the path is not a clean absolute path")
	}
	if p != home && !strings.HasPrefix(p, home+"/") {
		return "", errors.New("the path is not in the project's home")
	}
	return p, nil
}

// answer runs a file request.
func (f *files) answer(ctx context.Context, req *agentv1.AgentRequest, fr *agentv1.FileRequest) *agentv1.AgentResponse {
	name, uid := fr.GetAccount(), fr.GetUid()
	invalid := func(msg string) *agentv1.AgentResponse {
		return requestError(req, agentv1.AgentError_CODE_INVALID, msg)
	}
	if account.CheckName(name) != nil || account.CheckUID(uid) != nil {
		return invalid("the account's name or UID is not valid")
	}
	if c := fr.GetClient(); c == "" || len(c) > 64 {
		return invalid("the client is not valid")
	}
	if !f.hasAccount(name, uid) {
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "the project is not on this server")
	}
	home := f.home(name)
	var paths []string
	switch op := fr.GetOp().(type) {
	case *agentv1.FileRequest_List:
		paths = []string{op.List.GetPath()}
	case *agentv1.FileRequest_MakeDirectory:
		paths = []string{op.MakeDirectory.GetPath()}
	case *agentv1.FileRequest_Rename:
		paths = []string{op.Rename.GetFrom(), op.Rename.GetTo()}
	case *agentv1.FileRequest_Remove:
		paths = []string{op.Remove.GetPath()}
	case *agentv1.FileRequest_ChangeMode:
		paths = []string{op.ChangeMode.GetPath()}
	case *agentv1.FileRequest_Read:
		paths = []string{op.Read.GetPath()}
	case *agentv1.FileRequest_Write:
		paths = []string{op.Write.GetPath()}
	case *agentv1.FileRequest_Find:
		paths = []string{op.Find.GetPath()}
	case *agentv1.FileRequest_Pack:
		paths = []string{op.Pack.GetPath()}
	default:
		return requestError(req, agentv1.AgentError_CODE_UNSUPPORTED, "this agent does not know this file operation")
	}
	for _, p := range paths {
		if _, err := within(home, p); err != nil {
			return invalid(err.Error())
		}
	}
	if f.own != nil {
		switch op := fr.GetOp().(type) {
		case *agentv1.FileRequest_Find:
			return f.own.find(ctx, uid, op.Find)
		case *agentv1.FileRequest_Pack:
			return f.own.pack(ctx, req, name, uid, op.Pack.GetPath())
		}
	}
	s, release, err := f.session(name, uid, fr.GetClient())
	if errors.Is(err, errNoSession) {
		return requestError(req, agentv1.AgentError_CODE_BUSY, err.Error())
	}
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	c := s.client
	var resp *agentv1.AgentResponse
	switch op := fr.GetOp().(type) {
	case *agentv1.FileRequest_List:
		resp, err = listFiles(c, op.List.GetPath())
	case *agentv1.FileRequest_MakeDirectory:
		err = makeDirectory(c, op.MakeDirectory.GetPath(), home)
	case *agentv1.FileRequest_Rename:
		err = renameFile(c, op.Rename.GetFrom(), op.Rename.GetTo(), home)
	case *agentv1.FileRequest_Remove:
		err = removeFile(ctx, c, op.Remove.GetPath(), op.Remove.GetRecursive(), home)
	case *agentv1.FileRequest_ChangeMode:
		err = changeMode(c, op.ChangeMode.GetPath(), op.ChangeMode.GetMode())
	case *agentv1.FileRequest_Read:
		resp, err = f.read(ctx, req, c, op.Read, release)
		handedOff = err == nil
	case *agentv1.FileRequest_Write:
		resp, err = f.write(ctx, req, c, op.Write, release)
		handedOff = err == nil
	}
	if err != nil {
		if lostSession(err) {
			f.drop(s)
		}
		return fileError(req, err)
	}
	if resp == nil {
		resp = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{}}}
	}
	return resp
}

// userError is a refusal in words for people.
type userError struct{ msg string }

func (e userError) Error() string { return e.msg }

// fileError turns an error of the account's sftp-server into an answer.
func fileError(req *agentv1.AgentRequest, err error) *agentv1.AgentResponse {
	var ue userError
	switch {
	case errors.As(err, &ue):
		return requestError(req, agentv1.AgentError_CODE_INVALID, ue.msg)
	case errors.Is(err, fs.ErrNotExist):
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "no such file or folder")
	case errors.Is(err, fs.ErrPermission):
		return requestError(req, agentv1.AgentError_CODE_INVALID, "the project's user may not do this here (permission denied)")
	}
	var se *sftp.StatusError
	if errors.As(err, &se) {
		return requestError(req, agentv1.AgentError_CODE_INVALID, se.Error())
	}
	return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
}

// lostSession reports whether an error means the sftp-server went away.
func lostSession(err error) bool {
	var ue userError
	var se *sftp.StatusError
	return !errors.As(err, &ue) && !errors.As(err, &se) && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission)
}

func entryOf(fi fs.FileInfo) *agentv1.FileEntry {
	t := "other"
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		t = "link"
	case fi.IsDir():
		t = "directory"
	case fi.Mode().IsRegular():
		t = "file"
	}
	return &agentv1.FileEntry{
		Name: fi.Name(), Type: t, Size: uint64(max(fi.Size(), 0)), //nolint:gosec // not negative
		Mode: uint32(fi.Mode().Perm()), Modified: timestamppb.New(fi.ModTime()),
	}
}

// listFiles returns a folder's entries, folders first, as lstat sees them,
// with links' targets, within one answer's size.
func listFiles(c *sftp.Client, dir string) (*agentv1.AgentResponse, error) {
	fi, err := c.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, userError{"this is not a folder"}
	}
	infos, err := c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	entries := make([]*agentv1.FileEntry, 0, len(infos))
	for _, info := range infos {
		e := entryOf(info)
		if e.GetType() == "link" {
			if target, err := c.ReadLink(path.Join(dir, info.Name())); err == nil {
				e.LinkTarget = target
			}
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b *agentv1.FileEntry) int {
		if da, db := a.GetType() == "directory", b.GetType() == "directory"; da != db {
			if da {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.GetName(), b.GetName())
	})
	out := &agentv1.FileResponse{}
	size := 0
	for _, e := range entries {
		if size += proto.Size(e) + 8; size > maxListAnswer {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, e)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: out}}, nil
}

// exists reports whether a path is there, link or not.
func exists(c *sftp.Client, p string) (bool, error) {
	_, err := c.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func makeDirectory(c *sftp.Client, p, home string) error {
	if p == home {
		return userError{"the home is there already"}
	}
	if there, err := exists(c, p); err != nil || there {
		return cmp.Or(err, error(userError{"a file or folder of that name is there already"}))
	}
	return c.Mkdir(p)
}

func renameFile(c *sftp.Client, from, to, home string) error {
	if from == home || to == home {
		return userError{"the home cannot be moved"}
	}
	if to == from || strings.HasPrefix(to, from+"/") {
		return userError{"a folder cannot move into itself"}
	}
	if there, err := exists(c, to); err != nil || there {
		return cmp.Or(err, error(userError{"a file or folder of that name is there already"}))
	}
	return c.Rename(from, to)
}

// removeFile deletes a file, a link or a folder; with recursive, what is
// in the folder first, without following links. It stops when ctx ends.
func removeFile(ctx context.Context, c *sftp.Client, p string, recursive bool, home string) error {
	if p == home {
		return userError{"the home cannot be deleted"}
	}
	fi, err := c.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return c.Remove(p)
	}
	if recursive {
		infos, err := c.ReadDir(p)
		if err != nil {
			return err
		}
		for _, info := range infos {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := removeFile(ctx, c, path.Join(p, info.Name()), true, home); err != nil {
				return err
			}
		}
	}
	if err := c.RemoveDirectory(p); err != nil {
		if !recursive {
			return userError{"the folder is not empty: delete what is in it too"}
		}
		return err
	}
	return nil
}

func changeMode(c *sftp.Client, p string, mode uint32) error {
	if mode > 0o777 {
		return userError{"use permission bits only, at most 0777"}
	}
	fi, err := c.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return userError{"a link has no permissions of its own: change those of what it points to"}
	}
	return c.Chmod(p, fs.FileMode(mode))
}

// read sends a file's bytes through the request's tunnel, after answering
// with the file. release is called once the bytes are sent.
func (f *files) read(ctx context.Context, req *agentv1.AgentRequest, c *sftp.Client, r *agentv1.ReadFile, release func()) (*agentv1.AgentResponse, error) {
	fi, err := c.Lstat(r.GetPath())
	if err != nil {
		return nil, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil, userError{"this is a link: open the file it points to"}
	}
	if !fi.Mode().IsRegular() {
		return nil, userError{"this is not a file"}
	}
	if uint64(fi.Size()) > r.GetMaxSize() { //nolint:gosec // a regular file's size
		return nil, userError{fmt.Sprintf("the file has %d bytes, more than %d", fi.Size(), r.GetMaxSize())}
	}
	file, err := c.Open(r.GetPath())
	if err != nil {
		return nil, err
	}
	tun, err := openTunnel(ctx, req)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	go func() {
		over := drainTunnel(tun)
		end := &agentv1.TunnelEnd{}
		buf := make([]byte, terminalChunk)
		var sent uint64
		for {
			n, err := file.Read(buf)
			if n > 0 {
				if sent += uint64(n); sent > r.GetMaxSize() {
					end = &agentv1.TunnelEnd{ExitCode: 1, Reason: "the file grew past the limit while it was read"}
					break
				}
				if tun.Send(&agentv1.TunnelRequest{Data: append([]byte(nil), buf[:n]...)}) != nil {
					break // endTunnel finds the same
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				end = &agentv1.TunnelEnd{ExitCode: 1, Reason: "read the file: " + err.Error()}
				break
			}
		}
		_ = file.Close()
		release() // another transfer may start while this one's end travels
		endTunnel(tun, end, over, tunnelLinger)
	}()
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{Entry: entryOf(fi)}}}, nil
}

// write takes a file's new bytes through the request's tunnel: into a new
// file beside it, which then takes its place with its mode. release is
// called once the bytes are in place, or given up.
func (f *files) write(ctx context.Context, req *agentv1.AgentRequest, c *sftp.Client, w *agentv1.WriteFile, release func()) (*agentv1.AgentResponse, error) {
	p, size := w.GetPath(), w.GetSize()
	if size > maxWriteSize {
		return nil, userError{"the file is larger than 4 GiB"}
	}
	mode := fs.FileMode(0o644)
	fi, err := c.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case w.GetCreate():
		return nil, userError{"a file or folder of that name is there already"}
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, userError{"this is a link: save the file it points to"}
	case !fi.Mode().IsRegular():
		return nil, userError{"this is not a file"}
	default:
		mode = fi.Mode().Perm()
	}
	dir := path.Dir(p)
	if di, err := c.Stat(dir); err != nil || !di.IsDir() {
		return nil, cmp.Or(err, error(userError{"the folder is not there"}))
	}
	tmp := path.Join(dir, ".innkeeper-"+randomHex(8)+".tmp")
	file, err := c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	tun, err := openTunnel(ctx, req)
	if err != nil {
		_ = file.Close()
		_ = c.Remove(tmp)
		return nil, err
	}
	go func() {
		end := f.receive(c, file, tmp, p, size, mode, tun)
		release()
		endTunnel(tun, end, drainTunnel(tun), tunnelLinger)
	}()
	return nil, nil
}

// receive writes size bytes from the tunnel into tmp, then puts it in
// place of p. It returns how the write ended.
func (f *files) receive(c *sftp.Client, file *sftp.File, tmp, p string, size uint64, mode fs.FileMode, tun tunnel) *agentv1.TunnelEnd {
	fail := func(reason string) *agentv1.TunnelEnd {
		_ = file.Close()
		_ = c.Remove(tmp)
		return &agentv1.TunnelEnd{ExitCode: 1, Reason: reason}
	}
	var got uint64
	for got < size {
		r, err := tun.Receive()
		if err != nil {
			return fail("the transfer stopped before the end")
		}
		d := r.GetData()
		if got+uint64(len(d)) > size {
			return fail("more bytes came than announced")
		}
		if _, err := file.Write(d); err != nil {
			return fail("write the file: " + err.Error())
		}
		got += uint64(len(d))
	}
	if err := file.Close(); err != nil {
		return fail("write the file: " + err.Error())
	}
	if err := c.Chmod(tmp, mode); err != nil {
		return fail("set the file's mode: " + err.Error())
	}
	if err := c.PosixRename(tmp, p); err != nil {
		return fail("put the file in place: " + err.Error())
	}
	return &agentv1.TunnelEnd{}
}

// openTunnel opens the request's tunnel on the stream's connection, for as
// long as the stream lasts.
func openTunnel(ctx context.Context, req *agentv1.AgentRequest) (tunnel, error) {
	opener, ok := tunnelsFrom(ctx)
	if !ok {
		return nil, errors.New("the agent cannot open a tunnel")
	}
	return opener.open(opener.base, req.GetId()) //nolint:contextcheck // the transfer lasts as long as the stream, not the request
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}
