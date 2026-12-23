// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// Reading from a backup (ADR-0028, decision 7) is the same service's work: in
// the sandbox, as the backups' own user. It sees the project's repository,
// read-only, and nothing of the project. What it reads comes out through a
// pipe to the agent, and so a reading ends with the agent.

// Source is a backup to read from.
type Source struct {
	Account string
	// Repository is the ID of the project's folder in Place.
	Repository string
	Password   string
	Snapshot   string
	Place      Place
}

var snapshotForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s Source) check() error {
	if !snapshotForm.MatchString(s.Snapshot) {
		return errors.New("the backup's snapshot is not valid")
	}
	return Check(s.Repository, s.Account, s.Repository, s.Password, Keep{Days: 1}, 0)
}

// The folders of a backup, and its files that a restore reads.
const (
	InFiles     = insideFiles
	InDatabases = insideDatabases
	InVolumes   = "/" + volumesDir
	inServer    = insideConfig + "/" + ServerFile
)

// Node is a file, a folder or a link in a backup.
type Node struct {
	// Path is where it is in the backup, such as /files/sites/shop.
	Path string      `json:"path"`
	Type string      `json:"type"`
	Size uint64      `json:"size"`
	Mode fs.FileMode `json:"mode"`
	UID  uint32      `json:"uid"`
	GID  uint32      `json:"gid"`
	Time time.Time   `json:"mtime"`
}

// The types of nodes that a restore puts back.
const (
	TypeFile   = "file"
	TypeFolder = "dir"
	TypeLink   = "symlink"
)

// Reading is what a reading is to do, in a Task.
type Reading struct {
	Snapshot string `json:"snapshot"`
	Path     string `json:"path"`
	// List lists a file, or a folder and what is in it, as restic's JSON;
	// Below also what is in the folders in it. Without List, the content comes:
	// of a folder as an Archive.
	List    bool    `json:"list,omitempty"`
	Below   bool    `json:"below,omitempty"`
	Archive Archive `json:"archive,omitempty"`
}

// Archive is a kind of archive that a folder's content comes as.
type Archive string

// The kinds of archives.
const (
	Tar Archive = "tar"
	Zip Archive = "zip"
)

// readDir has a folder for each reading, on tmpfs.
const readDir = "/run/innkeeper/backup-read"

// maxReadings is how many run at once.
const maxReadings = 4

// readLimit is how long one may take.
const readLimit = 12 * time.Hour

// Reader reads from one backup.
type Reader struct {
	host *Host
	src  Source
	// slow readings wait for somebody else, and do not count among those that
	// run at once.
	slow bool
}

// Reader returns what reads from a backup.
func (h *Host) Reader(src Source) (*Reader, error) {
	if err := src.check(); err != nil {
		return nil, err
	}
	return &Reader{host: h, src: src}, nil
}

// Slow returns a reader for what somebody takes at their own pace. It is the
// caller who keeps those from being too many.
func (r *Reader) Slow() *Reader { return &Reader{host: r.host, src: r.src, slow: true} }

// List calls each for a file, or for a folder and what is in it: with below,
// all of it. There are no calls for what is not in the backup.
func (r *Reader) List(ctx context.Context, name string, below bool, each func(Node) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out, in := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := r.read(ctx, Reading{Path: name, List: true, Below: below}, in)
		_ = in.CloseWithError(err)
		done <- err
	}()
	d := json.NewDecoder(out)
	var err error
	for err == nil {
		var line struct {
			Node
			Kind string `json:"struct_type"`
		}
		if err = d.Decode(&line); err == nil && line.Kind == "node" {
			err = each(line.Node)
		}
	}
	cancel()
	_ = out.CloseWithError(err)
	read := <-done
	switch {
	case errors.Is(err, io.EOF):
		return read
	case read != nil && !errors.Is(read, context.Canceled) && !errors.Is(read, io.ErrClosedPipe) && errors.Is(err, read):
		return read
	}
	return err
}

// Copy writes a file's content.
func (r *Reader) Copy(ctx context.Context, name string, w io.Writer) error {
	return r.read(ctx, Reading{Path: name}, w)
}

// CopyFolder writes a folder's content as an archive.
func (r *Reader) CopyFolder(ctx context.Context, name string, as Archive, w io.Writer) error {
	return r.read(ctx, Reading{Path: name, Archive: as}, w)
}

// Server returns what the backup says of the server that it was made on.
func (r *Reader) Server(ctx context.Context) (ServerFacts, error) {
	var facts ServerFacts
	var b bytes.Buffer
	err := r.Copy(ctx, inServer, &b)
	if err == nil {
		err = json.Unmarshal(b.Bytes(), &facts)
	}
	return facts, err
}

// checkPath keeps to what a backup has, in the form that restic has it.
func checkPath(p string) error {
	if path.Clean(p) != p || strings.ContainsRune(p, 0) {
		return errors.New("the path is not clean")
	}
	for _, top := range []string{InFiles, InDatabases, InVolumes, insideConfig} {
		if p == top || strings.HasPrefix(p, top+"/") {
			return nil
		}
	}
	return errors.New("the path is not in the backup")
}

func (r *Reader) read(ctx context.Context, what Reading, w io.Writer) error {
	h := r.host
	if err := checkPath(what.Path); err != nil {
		return err
	}
	h.SweepReadings()
	if !r.slow {
		select {
		case h.slots() <- struct{}{}:
			defer func() { <-h.slots() }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	what.Snapshot = r.src.Snapshot
	id := make([]byte, 8)
	_, _ = rand.Read(id) // never fails (crypto/rand)
	name := hex.EncodeToString(id)
	dir := filepath.Join(h.Root, readDir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	t := Task{ID: r.src.Repository, Account: r.src.Account, Read: &what}
	s3, err := h.locate(&t, r.src.Place, folder(r.src.Repository), func() (string, error) {
		return existingDirectory(h.Root, r.src.Place.Directory, folder(r.src.Repository))
	}, filepath.Join(dir, RepositoryLink))
	if err != nil {
		return err
	}
	task, err := json.Marshal(t)
	if err != nil {
		return err
	}
	for file, body := range map[string]string{TaskFile: string(task), PasswordFile: r.src.Password, S3File: s3} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			return err
		}
	}
	run := h.Run
	if run == nil {
		run = readInSandbox
	}
	err = run(ctx, dir, "innkeeper-backup-read-"+name, r.src, w)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// SweepReadings removes what readings of an earlier agent left, with their
// passwords, when it was cut short. Those readings are over: they ended with
// it. It does so once, before the first reading of this agent.
func (h *Host) SweepReadings() {
	h.sweep.Do(func() { _ = os.RemoveAll(filepath.Join(h.Root, readDir)) })
}

// slots has room for as many readings as may run at once.
func (h *Host) slots() chan struct{} {
	h.once.Do(func() { h.readings = make(chan struct{}, maxReadings) })
	return h.readings
}

// readInSandbox runs `innkeeperd backup read` with the hardening of
// innkeeper-backup-copy@.service.
func readInSandbox(ctx context.Context, dir, unit string, src Source, w io.Writer) error {
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit, "--description=Innkeeper: reading from a backup of " + src.Account}
	for _, p := range readProperties(dir, src) {
		args = append(args, "--property="+p)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", append(args, "--", "/usr/bin/innkeeperd", "backup", "read")...) //nolint:gosec // no shell, and the names were checked
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	// systemd-run only watches the service.
	cmd.Cancel = func() error {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = exec.CommandContext(stop, "/usr/bin/systemctl", "stop", unit+".service").Run() //nolint:gosec // our own unit
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 10 * time.Second
	stderr := &dump.Tail{}
	cmd.Stdout, cmd.Stderr = w, stderr
	if err := cmd.Run(); err != nil {
		if said := strings.TrimPrefix(stderr.String(), "innkeeperd: "); said != "" {
			return errors.New(said)
		}
		return fmt.Errorf("read from the backup: %w", err)
	}
	return nil
}

// readProperties are the service's settings: those of
// innkeeper-backup-copy@.service (a test compares them), but it may not read
// others' files, nor write to the repository.
func readProperties(dir string, src Source) []string {
	p := []string{
		"User=" + User, "Group=" + User, "AmbientCapabilities=", "CapabilityBoundingSet=", "NoNewPrivileges=yes",
		"TemporaryFileSystem=/:ro",
		"BindReadOnlyPaths=-" + filepath.Join(dir, RepositoryLink) + ":" + insideRepository + ":norbind",
		"BindReadOnlyPaths=/usr/bin/innkeeperd /opt/innkeeper/tools",
		"BindReadOnlyPaths=-/etc/resolv.conf -/etc/hosts -/etc/nsswitch.conf -/etc/ssl -/etc/pki -/usr/share/ca-certificates",
		"PrivateTmp=yes",
		"LoadCredential=" + TaskFile + ":" + filepath.Join(dir, TaskFile),
		"LoadCredential=" + PasswordFile + ":" + filepath.Join(dir, PasswordFile),
		"LoadCredential=" + S3File + ":" + filepath.Join(dir, S3File),
		"Nice=10", "UMask=0077", "PrivateDevices=yes", "ProtectProc=invisible", "ProcSubset=pid", "ProtectClock=yes", "ProtectControlGroups=yes",
		"ProtectHostname=yes", "ProtectKernelLogs=yes", "ProtectKernelModules=yes", "ProtectKernelTunables=yes",
		"RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX", "RestrictNamespaces=yes", "RestrictRealtime=yes", "RestrictSUIDSGID=yes",
		"LockPersonality=yes", "MemoryDenyWriteExecute=yes", "SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM",
		"SELinuxContext=-system_u:system_r:unconfined_service_t:s0",
		fmt.Sprintf("RuntimeMaxSec=%d", int(readLimit.Seconds())), "TimeoutStopSec=30",
	}
	if src.Place.S3 != nil {
		p = append(p, "CacheDirectory="+filepath.Base(CacheDir)+"/"+src.Account, "CacheDirectoryMode=0700")
	}
	return p
}

// read does a reading, in the sandbox. Without a lock: the agent makes no
// backup of a project while one of its backups is put back. A download may meet
// one that removes old data. It breaks off then, and can be tried again.
func (s *service) read(ctx context.Context, w io.Writer) error {
	t, err := s.task()
	if err != nil {
		return err
	}
	r := t.Read
	if r == nil || account.CheckName(t.Account) != nil {
		return errors.New("there is nothing to read")
	}
	var args []string
	switch {
	case r.List && r.Below:
		args = []string{"ls", "--no-lock", "--json", "--recursive", r.Snapshot, r.Path}
	case r.List:
		args = []string{"ls", "--no-lock", "--json", r.Snapshot, r.Path}
	case r.Archive == Tar || r.Archive == Zip:
		args = []string{"dump", "--no-lock", "--quiet", "--archive", string(r.Archive), r.Snapshot + ":" + r.Path, "/"}
	default:
		args = []string{"dump", "--no-lock", "--quiet", r.Snapshot, r.Path}
	}
	out := s.execTo(ctx, t, w, args...)
	if out.code != 0 {
		return errors.New(out.problem("read from the backup"))
	}
	return nil
}
