// SPDX-License-Identifier: AGPL-3.0-only

package archives

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// Verb is the command of innkeeperd that reads an archive.
const Verb = "archive"

const (
	// readingsDir has a folder for each reading: rootName in it is all that it sees of a file
	// system, and linksName has links to what appears in there.
	readingsDir = "/run/innkeeper/archives"
	rootName    = "root"
	linksName   = "links"
	// inside is where it sees that.
	inside = "/archive"
	// Under inside, an archive is called fileName, with the ending of a part if it has
	// parts, or folderName if it is a folder; and what was packed on a running server
	// packedName.
	fileName, folderName, packedName = "file", "folder", "packed"
	partEnding                       = ".part"

	// longest is how long a reading may take: it waits for the databases that are filled from
	// it.
	longest = 24 * time.Hour
)

// Place is where an archive lies: at Path, or, with Packed, the folder at Path that the
// account of a running server was packed into.
type Place struct {
	Path   string
	Packed bool
}

// Reader reads archives.
type Reader struct {
	// Root is where the file system begins; empty for /.
	Root string
	// Run runs the program with what lies in view as its archive, and has it write to out. Nil
	// is for the sandbox. Tests run it by themselves.
	Run func(ctx context.Context, view []View, args []string, out *os.File) error
}

// View is something that a reading sees: At, whatever it is called outside.
type View struct{ At, Name string }

// views says what of a place a reading sees.
func (p Place) views() ([]View, int64, error) {
	if p.Packed {
		return []View{{p.Path, packedName}}, sizeOf(p.Path), nil
	}
	files, err := cpmove.Files(p.Path)
	if err != nil {
		return nil, 0, err
	}
	if files == nil {
		return []View{{p.Path, folderName}}, 0, nil
	}
	out, size := make([]View, 0, len(files)), int64(0)
	for _, f := range files {
		name := fileName
		if cpmove.PartOf(f) != "" {
			name += partEnding + f[strings.LastIndex(f, partEnding)+len(partEnding):]
		}
		out = append(out, View{f, name})
		if st, err := os.Stat(f); err == nil {
			size += st.Size()
		}
	}
	return out, size, nil
}

// sizeOf is how large the archive of a packed account is.
func sizeOf(dir string) int64 {
	n := int64(0)
	for _, f := range oldserver.Archives {
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil {
			n += st.Size()
		}
	}
	return n
}

// Archive is one that is read in the sandbox.
type Archive struct {
	*cpmove.Archive
	rows *reading
}

// Look opens an archive for All.
func (r *Reader) Look(ctx context.Context, p Place, lim cpmove.Limits) (*Archive, error) {
	return r.open(ctx, ModeLook, p, lim)
}

// Entries opens an archive for Walk. Close it soon after, as the program goes on until then.
func (r *Reader) Entries(ctx context.Context, p Place, lim cpmove.Limits) (*Archive, error) {
	return r.open(ctx, ModeEntries, p, lim)
}

func (r *Reader) open(ctx context.Context, mode string, p Place, lim cpmove.Limits) (*Archive, error) {
	view, size, err := p.views()
	if err != nil {
		return nil, err
	}
	limits, err := json.Marshal(lim)
	if err != nil {
		return nil, err
	}
	in, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	run := r.Run
	if run == nil {
		run = r.inSandbox
	}
	ended := make(chan struct{})
	var why error
	go func() {
		defer close(ended)
		why = run(ctx, view, []string{mode, string(limits)}, out)
		_ = out.Close()
	}()
	at := &atomic.Int64{}
	rows := newReading(&ending{in, func() error {
		<-ended
		if err := ctx.Err(); err != nil {
			return err
		}
		return why
	}}, at)
	return &Archive{Archive: cpmove.From(rows, size, at, func() {
		cancel()
		_ = in.Close()
		<-ended
	}), rows: rows}, nil
}

// ending is the reading's end of the pipe. When nothing more comes, it asks why.
type ending struct {
	io.Reader
	why func() error
}

func (e *ending) Read(p []byte) (int, error) {
	n, err := e.Reader.Read(p)
	if err != nil {
		if why := e.why(); why != nil {
			return n, &endedError{why}
		}
	}
	return n, err
}

// endedError is why the program ended before it said that it was done.
type endedError struct{ error }

// maxLook bounds the JSON of a look.
const maxLook = 256 << 20

// All returns what a look found.
func (a *Archive) All() (*cpmove.Manifest, *cpmove.Contents, error) {
	var manifest, contents []byte
	for {
		kind, row, err := a.rows.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch {
		case len(manifest)+len(contents)+len(row) > maxLook:
			return nil, nil, fmt.Errorf("%w: its list takes more than %d MB", cpmove.ErrLimit, maxLook>>20)
		case kind == rowManifest:
			manifest = append(manifest, row...)
		case kind == rowContents:
			contents = append(contents, row...)
		default:
			return nil, nil, errRows
		}
	}
	m, c := &cpmove.Manifest{}, &cpmove.Contents{}
	if json.Unmarshal(manifest, m) != nil || json.Unmarshal(contents, c) != nil {
		return nil, nil, errRows
	}
	return m, c, nil
}

// Main is the program: innkeeperd archive look|entries LIMITS.
func Main(args []string, out io.Writer) error {
	if err := closed("/"); err != nil {
		return err
	}
	return read(inside, args, out)
}

// closed makes sure that the program sees nothing of the server. It may read any file that
// it sees, so it rather does not begin.
func closed(root string) error {
	for _, p := range []string{"etc/passwd", "etc/shadow", "home", "var/lib", "usr/lib", "boot"} {
		if _, err := os.Lstat(filepath.Join(root, p)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("the archive is not read: what reads it would see other files of the server, too")
		}
	}
	return nil
}

func read(dir string, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: innkeeperd archive look|entries LIMITS (the agent runs this)")
	}
	var lim cpmove.Limits
	if err := json.Unmarshal([]byte(args[1]), &lim); err != nil {
		return err
	}
	a, err := openIn(dir)
	if err != nil {
		r := newRows(out)
		return errors.Join(r.problem(err), r.flush())
	}
	defer a.Close()
	return write(out, args[0], a, lim)
}

// openIn opens what there is to see.
func openIn(dir string) (*cpmove.Archive, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	if len(names) == 0 {
		return nil, errors.New("there is no archive")
	}
	at := filepath.Join(dir, names[0])
	if names[0] == packedName {
		a, _, err := oldserver.Open(at)
		return a, err
	}
	return cpmove.Open(at)
}

// Here is a Reader.Run without a sandbox, in the process that calls it. It is for tests.
func Here(_ context.Context, view []View, args []string, out *os.File) error {
	dir, err := os.MkdirTemp("", "ik-archive-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for _, v := range view {
		if err := os.Symlink(v.At, filepath.Join(dir, v.Name)); err != nil {
			return err
		}
	}
	return read(dir, args, out)
}

// inSandbox runs the program in a unit of its own.
func (r *Reader) inSandbox(ctx context.Context, view []View, args []string, out *os.File) error {
	id := make([]byte, 8)
	_, _ = rand.Read(id) // never fails (crypto/rand)
	name := hex.EncodeToString(id)
	dir := filepath.Join(r.Root, readingsDir, name)
	// This may be the first that makes something in /run/innkeeper, which others must be able to
	// pass through.
	if err := errors.Join(sysfile.MkdirAll(filepath.Dir(filepath.Join(r.Root, readingsDir))), os.MkdirAll(filepath.Join(dir, linksName), 0o700),
		os.Mkdir(filepath.Join(dir, rootName), 0o700)); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// The user that is made up has to get into it, whatever the agent's umask is.
	if err := os.Chmod(filepath.Join(dir, rootName), 0o755); err != nil { //nolint:gosec // it is empty, and in a folder of root's
		return err
	}
	// Links, as systemd reads spaces and colons in a name in ways of its own.
	for _, v := range view {
		if err := os.Symlink(v.At, filepath.Join(dir, linksName, v.Name)); err != nil {
			return err
		}
	}
	unit := "innkeeper-archive-" + name
	argv := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit, "--description=Innkeeper: reading the archive of an account"}
	for _, p := range properties(dir, view) {
		argv = append(argv, "--property="+p)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", append(append(argv, "--", "/usr/bin/innkeeperd", Verb), args...)...) //nolint:gosec // no shell, and the names are ours
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	// systemd-run only watches the service.
	cmd.Cancel = func() error {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = exec.CommandContext(stop, "/usr/bin/systemctl", "stop", unit+".service").Run() //nolint:gosec // our own unit
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 10 * time.Second
	said := &dump.Tail{}
	cmd.Stdout, cmd.Stderr = out, said
	if err := cmd.Run(); err != nil {
		if s := strings.TrimPrefix(said.String(), "innkeeperd: "); s != "" {
			return errors.New(s)
		}
		// So it is with systemd's own reasons, such as 200 for a folder that is not there.
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() >= 200 {
			return fmt.Errorf("the program that reads archives did not start: the server's journal says why, at %s.service", unit)
		}
		return errBroke
	}
	return nil
}

// properties are the sandbox's. It sees the archive and innkeeperd, and has nobody to talk
// to but the agent, through its output.
func properties(dir string, view []View) []string {
	out := []string{
		// A user that is made up for this one. Its one privilege is to read files whoever owns
		// them: archives are root's. The filter for calls has none that opens a file by its
		// number, with which this would reach beyond the view.
		//
		// The root is an empty folder of ours. TemporaryFileSystem=/ would not do: DynamicUser
		// comes with ProtectSystem=strict, and systemd leaves the server's root then.
		"RootDirectory=" + filepath.Join(dir, rootName),
		"DynamicUser=yes", "AmbientCapabilities=CAP_DAC_READ_SEARCH", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "NoNewPrivileges=yes",
		"BindReadOnlyPaths=/usr/bin/innkeeperd",
		"PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX", "IPAddressDeny=any", "PrivateIPC=yes", "PrivateTmp=yes",
		"Nice=10", "CPUQuota=100%", "OOMScoreAdjust=900", "OOMPolicy=stop", "MemoryHigh=900M", "MemoryMax=1G", "MemorySwapMax=0", "TasksMax=64", "UMask=0077",
		"PrivateDevices=yes", "ProtectProc=invisible", "ProcSubset=pid", "ProtectClock=yes", "ProtectControlGroups=yes", "ProtectHostname=yes",
		"ProtectKernelLogs=yes", "ProtectKernelModules=yes", "ProtectKernelTunables=yes",
		"RestrictNamespaces=yes", "RestrictRealtime=yes", "RestrictSUIDSGID=yes", "LockPersonality=yes", "MemoryDenyWriteExecute=yes",
		"SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM",
		// As in backup.readProperties.
		"SELinuxContext=system_u:system_r:unconfined_service_t:s0",
		// So that Go's collector keeps below what the unit may have.
		"Environment=GOMEMLIMIT=800MiB",
		fmt.Sprintf("RuntimeMaxSec=%d", int(longest.Seconds())), "TimeoutStopSec=30",
	}
	for _, v := range view {
		out = append(out, "BindReadOnlyPaths="+filepath.Join(dir, linksName, v.Name)+":"+inside+"/"+v.Name+":norbind")
	}
	return out
}
