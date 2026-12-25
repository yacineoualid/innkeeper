// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestReadProperties: a reading is as confined as a backup.
func TestReadProperties(t *testing.T) {
	unit, err := os.ReadFile("../../../packaging/systemd/innkeeper-backup-copy@.service")
	if err != nil {
		t.Fatal(err)
	}
	got := readProperties("/run/x", Source{Account: "alice"})
	_, service, _ := strings.Cut(string(unit), "[Service]\n")
	n := 0
	for l := range strings.Lines(service) {
		l = strings.TrimSpace(l)
		key, _, _ := strings.Cut(l, "=")
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
			continue
		case slices.Contains([]string{"Type", "ExecStart", "TimeoutStartSec", "TimeoutStopSec", "KillMode", "SyslogIdentifier", "LoadCredential", "BindPaths", "CacheDirectory", "CacheDirectoryMode", "Nice", "CPUSchedulingPolicy", "IOSchedulingClass"}, key):
			continue // what it does, not what it may do
		case key == "BindReadOnlyPaths" && strings.Contains(l, "%i"), strings.Contains(l, "CAP_DAC_READ_SEARCH"):
			continue // the project's files, which it does not see
		}
		n++
		l = strings.Replace(l, "SELinuxContext=-", "SELinuxContext=", 1) // see readProperties
		if !slices.Contains(got, l) {
			t.Errorf("a reading lacks %s", l)
		}
	}
	if n < 20 {
		t.Errorf("only %d settings in the unit", n)
	}
	// Those that run beside each other do not see into each other.
	own, err := os.ReadFile("../../../packaging/systemd/innkeeper-backup-own.service")
	if err != nil || !slices.Contains(got, "PrivateUsers=yes") || !strings.Contains(string(own), "\nPrivateUsers=yes\n") {
		t.Errorf("not in user namespaces of their own: %q, %v", got, err)
	}
	for _, p := range got {
		if strings.Contains(p, "BindPaths") || strings.Contains(p, "/home") || strings.Contains(p, "CAP_") || strings.HasPrefix(p, "CacheDirectory") {
			t.Errorf("a reading of a directory has %s", p)
		}
	}
}

const testSnapshot = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestReader(t *testing.T) {
	h := host(t)
	// What an earlier agent left goes with the first reading.
	write(t, h.Root+readDir+"/0123/password", "secret", 0o600)
	src := Source{Account: "alice", Repository: testRepository, Password: testPassword, Snapshot: testSnapshot, Place: Place{Directory: "/mnt/disk"}}
	for _, change := range []func(*Source){
		func(s *Source) { s.Snapshot = "latest" }, func(s *Source) { s.Account = "../alice" }, func(s *Source) { s.Repository = "x" }, func(s *Source) { s.Password = "" },
	} {
		bad := src
		change(&bad)
		if _, err := h.Reader(bad); err == nil {
			t.Errorf("%+v can be read", bad)
		}
	}
	r, err := h.Reader(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CopyFolder(t.Context(), InFiles, Tar, io.Discard); err == nil || !strings.Contains(err.Error(), "not in /mnt/disk any longer") {
		t.Errorf("a disk that is not mounted: %v", err)
	}
	if err := os.MkdirAll(h.Root+"/mnt/disk/projects/"+testRepository, 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	var seen string
	answer, fail := "", error(nil)
	h.Run = func(_ context.Context, dir, unit string, _ Source, w io.Writer) error {
		task, _ := os.ReadFile(dir + "/task")         //nolint:gosec // a test's
		password, _ := os.ReadFile(dir + "/password") //nolint:gosec // a test's
		if to, _ := os.Readlink(dir + "/repository"); to != h.Root+"/mnt/disk/projects/"+testRepository || string(password) != testPassword || !strings.HasPrefix(unit, "innkeeper-backup-read-") {
			t.Errorf("read %s from %s", unit, to)
		}
		seen = string(task)
		_, _ = io.WriteString(w, answer)
		return fail
	}
	for _, p := range []string{"/", "/etc", "/files/../config", "files", "/files/", "/filesx", "/files/a\x00"} {
		if err := r.CopyFolder(t.Context(), p, Tar, io.Discard); err == nil || seen != "" {
			t.Errorf("%q was read", p)
		}
	}
	answer = `{"message_type":"snapshot","struct_type":"snapshot","paths":["/files"]}
{"name":"files","type":"dir","path":"/files","uid":1,"gid":33,"mode":2147484104,"mtime":"2026-12-23T11:04:59.29Z","message_type":"node","struct_type":"node"}
{"name":"a","type":"file","path":"/files/a","uid":1,"gid":2,"size":3,"mode":416,"mtime":"2026-12-23T11:04:59.29Z","message_type":"node","struct_type":"node"}
`
	var nodes []Node
	list := func() error {
		nodes = nil
		return r.List(t.Context(), "/files", true, func(n Node) error { nodes = append(nodes, n); return nil })
	}
	if err := list(); err != nil || len(nodes) != 2 || nodes[0].Type != TypeFolder || nodes[0].GID != 33 || !nodes[0].Mode.IsDir() || nodes[1].Size != 3 || nodes[1].Mode != 0o640 {
		t.Errorf("listed %+v, %v", nodes, err)
	}
	if !strings.Contains(seen, `"read":{"snapshot":"`+testSnapshot+`","path":"/files","list":true,"below":true}`) || strings.Contains(seen, testPassword) {
		t.Errorf("the task: %s", seen)
	}
	// What was listed before it failed is no answer.
	fail = errors.New("the network went away")
	if err := list(); !errors.Is(err, fail) {
		t.Errorf("half a list: %v", err)
	}
	fail = nil
	stop := errors.New("enough")
	if err := r.List(t.Context(), "/files", false, func(Node) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("a caller that has enough: %v", err)
	}
	if left, _ := os.ReadDir(h.Root + readDir); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// archive makes a tar archive.
func archive(t *testing.T, entries ...tar.Header) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, h := range entries {
		body := ""
		if h.Typeflag == tar.TypeReg {
			body, h.Linkname = h.Linkname, ""
			h.Size = int64(len(body))
		}
		h.ModTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	_ = w.Close()
	return &b
}

func TestUnpack(t *testing.T) {
	old := unix.Umask(0)
	defer unix.Umask(old)
	dir := t.TempDir()
	// As the agent makes a site's document root: with a group that files get.
	if err := errors.Join(os.Mkdir(dir+"/public", 0o750), os.Chmod(dir+"/public", 0o750|fs.ModeSetgid)); err != nil {
		t.Fatal(err)
	}
	err := Unpack(archive(t,
		tar.Header{Name: "public/", Typeflag: tar.TypeDir, Mode: 0o2755},
		tar.Header{Name: "public/index.php", Typeflag: tar.TypeReg, Mode: 0o640, Linkname: "<?php"},
		tar.Header{Name: "public/tool", Typeflag: tar.TypeReg, Mode: 0o4755, Linkname: "x"},
		tar.Header{Name: "public/img/", Typeflag: tar.TypeDir, Mode: 0o2775},
		tar.Header{Name: "public/passwd", Typeflag: tar.TypeSymlink, Mode: 0o777, Linkname: "/etc/passwd"},
		tar.Header{Name: "public/fifo", Typeflag: tar.TypeFifo, Mode: 0o644},
		tar.Header{Name: "public/null", Typeflag: tar.TypeChar, Mode: 0o666, Devmajor: 1, Devminor: 3},
		tar.Header{Name: "locked/", Typeflag: tar.TypeDir, Mode: 0o500},
		tar.Header{Name: "locked/file", Typeflag: tar.TypeReg, Mode: 0o400, Linkname: "y"},
		tar.Header{Name: "pipe", Typeflag: tar.TypeReg, Mode: 0o644},
	), dir, Unpacking{Skip: []string{"pipe"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]fs.FileMode{
		"public": fs.ModeDir | fs.ModeSetgid | 0o750, "public/index.php": 0o640, "public/tool": 0o755, "public/img": fs.ModeDir | fs.ModeSetgid | 0o775,
		"public/passwd": fs.ModeSymlink | 0o777, "locked": fs.ModeDir | 0o500, "locked/file": 0o400,
	} {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || fi.Mode() != want {
			t.Errorf("%s: %v, %v", name, fi, err)
		} else if fi.Mode()&fs.ModeSymlink == 0 && fi.ModTime().Year() != 2026 {
			t.Errorf("%s is from %v", name, fi.ModTime())
		}
	}
	if entries, _ := os.ReadDir(dir + "/public"); len(entries) != 4 {
		t.Errorf("a FIFO or a device came along: %v", entries)
	}
	if _, err := os.Lstat(dir + "/pipe"); err == nil {
		t.Error("what was to be skipped is there")
	}
	_ = os.Chmod(dir+"/locked", 0o700) //nolint:gosec // to be removed

	// What a hostile archive tries.
	for name, entries := range map[string][]tar.Header{
		"out of the folder":     {{Name: "../evil", Typeflag: tar.TypeReg, Linkname: "x"}},
		"an absolute name":      {{Name: "/evil", Typeflag: tar.TypeReg, Linkname: "x"}},
		"through a link":        {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "."}, {Name: "l/evil", Typeflag: tar.TypeReg, Linkname: "x"}},
		"through a link, twice": {{Name: "d/", Typeflag: tar.TypeDir}, {Name: "d/l", Typeflag: tar.TypeSymlink, Linkname: "../.."}, {Name: "d/l/evil", Typeflag: tar.TypeReg, Linkname: "x"}},
		"over a link":           {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "../evil"}, {Name: "l", Typeflag: tar.TypeReg, Linkname: "x"}},
		"a folder over a link":  {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: ".."}, {Name: "l/", Typeflag: tar.TypeDir}, {Name: "l/evil", Typeflag: tar.TypeReg, Linkname: "x"}},
		"a folder that is not":  {{Name: "a/evil", Typeflag: tar.TypeReg, Linkname: "x"}},
	} {
		parent := t.TempDir()
		_ = os.Mkdir(parent+"/in", 0o700)
		if err := Unpack(archive(t, entries...), parent+"/in", Unpacking{}); err == nil {
			t.Errorf("%s: it was unpacked", name)
		}
		if _, err := os.Lstat(parent + "/evil"); err == nil {
			t.Errorf("%s: a file was written", name)
		}
	}
	// A cut archive is an error, not an end.
	b := archive(t, tar.Header{Name: "a", Typeflag: tar.TypeReg, Linkname: strings.Repeat("x", 2000)}).Bytes()
	if err := Unpack(bytes.NewReader(b[:1000]), t.TempDir(), Unpacking{}); err == nil {
		t.Error("half an archive was unpacked")
	}
}

// TestLiveRead reads with the restic that INNKEEPER_TEST_RESTIC names.
func TestLiveRead(t *testing.T) {
	restic := os.Getenv("INNKEEPER_TEST_RESTIC")
	if restic == "" {
		t.Skip("INNKEEPER_TEST_RESTIC is not set")
	}
	old := unix.Umask(0)
	defer unix.Umask(old)
	s, root := inSandbox(t, restic)
	write(t, s.config+"/"+ConfigFile, `{}`, 0o600)
	write(t, s.config+"/"+ServerFile, `{"format":1,"uid":100001,"web_gid":33}`, 0o600)
	odd := "sites/shop/a \"b\"\n:c/é"
	write(t, s.files+"/"+odd, "odd", 0o604)
	write(t, s.files+"/sites/shop/big", strings.Repeat("0123456789", 300_000), 0o644)
	if err := errors.Join(os.Symlink("big", s.files+"/sites/shop/link"), unix.Mkfifo(s.files+"/sites/shop/fifo", 0o644)); err != nil {
		t.Fatal(err)
	}
	h := host(t)
	repository := h.Root + "/mnt/disk/projects/" + testRepository
	if err := os.MkdirAll(filepath.Dir(repository), 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	made := s.test(t.Context(), t, Task{ID: testID, Account: "alice", Repository: repository, Keep: Keep{Days: 7}})
	if made.Problem != "" {
		t.Fatal(made.Problem)
	}
	h.Run = func(ctx context.Context, dir, _ string, _ Source, w io.Writer) error {
		// What a backup has at /files is in the test's folder here.
		var task Task
		b, _ := os.ReadFile(dir + "/task") //nolint:gosec // a test's
		if err := json.Unmarshal(b, &task); err != nil {
			return err
		}
		task.Read.Path = root + task.Read.Path
		b, _ = json.Marshal(task)
		write(t, dir+"/task", string(b), 0o600)
		write(t, root+"/restic-here", "#!/bin/sh\nRESTIC_REPOSITORY="+dir+"/repository exec "+restic+" \"$@\"\n", 0o700)
		in := &service{restic: root + "/restic-here", credentials: dir, cache: s.cache, tmp: s.tmp, log: io.Discard}
		return in.read(ctx, w)
	}
	r, err := h.Reader(Source{Account: "alice", Repository: testRepository, Password: testPassword, Snapshot: made.Snapshot, Place: Place{Directory: "/mnt/disk"}})
	if err != nil {
		t.Fatal(err)
	}
	if facts, err := r.Server(t.Context()); err != nil || facts.UID != 100001 || facts.WebGID != 33 {
		t.Errorf("the server: %+v, %v", facts, err)
	}
	list := func(name string, below bool) string {
		t.Helper()
		var out []string
		if err := r.List(t.Context(), name, below, func(n Node) error {
			out = append(out, strings.TrimPrefix(n.Path, root)+" "+n.Type)
			return nil
		}); err != nil {
			t.Error(err)
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	for _, tc := range []struct {
		name  string
		below bool
		want  string
	}{
		{"/files/sites", false, "/files/sites dir, /files/sites/shop dir"},
		{"/files/sites/shop", false, "/files/sites/shop dir, /files/sites/shop/a \"b\"\n:c dir, /files/sites/shop/big file, /files/sites/shop/fifo fifo, /files/sites/shop/link symlink"},
		{"/files/" + filepath.Dir(odd), true, "/files/sites/shop/a \"b\"\n:c dir, /files/sites/shop/a \"b\"\n:c/é file"},
		{"/files/" + odd, false, "/files/sites/shop/a \"b\"\n:c/é file"},
		{"/files/none", true, ""},
	} {
		if got := list(tc.name, tc.below); got != tc.want {
			t.Errorf("%s has %s", tc.name, got)
		}
	}
	var b bytes.Buffer
	if err := r.Copy(t.Context(), "/files/"+odd, &b); err != nil || b.String() != "odd" {
		t.Errorf("a file: %q, %v", b.String(), err)
	}
	if err := r.Copy(t.Context(), "/files/none", io.Discard); err == nil || !strings.HasPrefix(err.Error(), "Could not read from the backup: ") {
		t.Errorf("a file that is not there: %v", err)
	}
	// Unpacked, a folder is as it was, but for the FIFO.
	pr, pw := io.Pipe()
	go func() { _ = pw.CloseWithError(r.CopyFolder(t.Context(), "/files/sites/shop", Tar, pw)) }()
	back := t.TempDir()
	if err := Unpack(pr, back, Unpacking{Skip: []string{"fifo"}}); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "diff", "-r", "--no-dereference", s.files+"/sites/shop", back).CombinedOutput(); err == nil || strings.TrimSpace(string(out)) != "Only in "+s.files+"/sites/shop: fifo" {
		t.Errorf("unpacked: %s, %v", out, err)
	}
	if a, _ := os.Stat(s.files + "/" + odd); a == nil {
		t.Error("the file is gone")
	} else if b, err := os.Stat(back + strings.TrimPrefix("/"+odd, "/sites/shop")); err != nil || b.Mode() != a.Mode() || !b.ModTime().Equal(a.ModTime().Round(time.Second)) {
		t.Errorf("mode and time: %v, %v", b, err)
	}
	// As a ZIP archive, it has the same content.
	b.Reset()
	if err := r.CopyFolder(t.Context(), "/files/sites/shop", Zip, &b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	sizes := map[string]uint64{}
	for _, f := range z.File {
		sizes[f.Name] = f.UncompressedSize64
	}
	if sizes["big"] != 3_000_000 || sizes[strings.TrimPrefix(odd, "sites/shop/")] != 3 || sizes["link"] != 3 || b.Len() > 100_000 {
		t.Errorf("a ZIP archive of %d bytes with %v", b.Len(), sizes)
	}
}

func TestOwners(t *testing.T) {
	o := Owners{UID: 100000, IDBase: 1_000_000_000}
	for id, want := range map[int]int{100000: 0, 1_000_000_000: 1, 1_000_000_998: 999, 1_000_065_535: 65536, 1_000_065_536: 0, 999_999_999: 0, 0: 0, 33: 0} {
		if got := o.inside(id); got != want {
			t.Errorf("%d is %d in the containers, want %d", id, got, want)
		}
	}
	if got := (Owners{UID: 100000}).inside(5); got != 0 {
		t.Errorf("without containers: %d", got)
	}
	cmd := UnpackCommand("/x", Unpacking{Owners: &o, Skip: []string{"a", "b"}})
	if !slices.Equal(cmd[1:], []string{"backup", "unpack", "--owners=100000:1000000000", "/x", "a", "b"}) {
		t.Errorf("the command is %q", cmd)
	}
	if back, err := ParseOwners(o.String()); err != nil || *back != o {
		t.Errorf("read back: %v, %v", back, err)
	}
	for _, bad := range []string{"", "1", "a:b", "1:", ":1", "1:-1", "1:4294967296", "1:2:3"} {
		if _, err := ParseOwners(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

// TestUnpackVolume: a volume's files keep their users and their modes.
// TestUnpackKeepsTheProjectsGroup: a folder of the web servers' hands their
// group down, but not to what had the project's own.
func TestUnpackKeepsTheProjectsGroup(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only root may give files to other groups")
	}
	old := unix.Umask(0)
	defer unix.Umask(old)
	dir := t.TempDir()
	if err := errors.Join(os.Mkdir(dir+"/public", 0o750), os.Chown(dir+"/public", -1, 4711), os.Chmod(dir+"/public", 0o750|fs.ModeSetgid)); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(archive(t,
		tar.Header{Name: "public/", Typeflag: tar.TypeDir, Mode: 0o2750, Uid: 1000, Gid: 33},
		tar.Header{Name: "public/index.php", Typeflag: tar.TypeReg, Mode: 0o640, Uid: 1000, Gid: 33, Linkname: "x"},
		tar.Header{Name: "public/closed", Typeflag: tar.TypeReg, Mode: 0o440, Uid: 1000, Gid: 1000, Linkname: "x"},
		tar.Header{Name: "public/link", Typeflag: tar.TypeSymlink, Mode: 0o777, Uid: 1000, Gid: 1000, Linkname: "closed"},
		tar.Header{Name: "public/own/", Typeflag: tar.TypeDir, Mode: 0o550, Uid: 1000, Gid: 1000},
		tar.Header{Name: "public/own/a", Typeflag: tar.TypeReg, Mode: 0o600, Uid: 1000, Gid: 1000, Linkname: "x"},
		tar.Header{Name: "public/img/", Typeflag: tar.TypeDir, Mode: 0o2750, Uid: 1000, Gid: 33},
	), dir, Unpacking{}); err != nil {
		t.Fatal(err)
	}
	own := strconv.Itoa(os.Getegid())
	for name, want := range map[string]string{
		"": "42750 4711", "/index.php": "100640 4711", "/closed": "100440 " + own, "/link": "120777 " + own, "/own": "40550 " + own, "/own/a": "100600 " + own, "/img": "42750 4711",
	} {
		var st unix.Stat_t
		if err := unix.Lstat(dir+"/public"+name, &st); err != nil {
			t.Error(err)
		} else if got := fmt.Sprintf("%o %d", st.Mode, st.Gid); got != want {
			t.Errorf("public%s is %s, want %s", name, got, want)
		}
	}
}

func TestUnpackVolume(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only root may give files to others")
	}
	old := unix.Umask(0)
	defer unix.Umask(old)
	dir := t.TempDir()
	if err := Unpack(archive(t,
		tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700, Uid: 5998, Gid: 5998},
		tar.Header{Name: "PG_VERSION", Typeflag: tar.TypeReg, Mode: 0o600, Uid: 5998, Gid: 5998, Linkname: "16"},
		tar.Header{Name: "su", Typeflag: tar.TypeReg, Mode: 0o6755, Uid: 1000, Gid: 5041, Linkname: "x"},
		tar.Header{Name: "locked/", Typeflag: tar.TypeDir, Mode: 0o3510, Uid: 5000, Gid: 1000},
		tar.Header{Name: "locked/a", Typeflag: tar.TypeReg, Mode: 0, Uid: 0, Gid: 0, Linkname: "a"},
		tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Mode: 0o777, Uid: 5998, Gid: 1000, Linkname: "/etc/shadow"},
	), dir, Unpacking{Owners: &Owners{UID: 1000, IDBase: 5000}}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"": "40700 999 999", "PG_VERSION": "100600 999 999", "su": "106755 0 42", "locked": "43510 1 0", "locked/a": "100000 0 0", "link": "120777 999 0",
	} {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(dir, name), &st); err != nil {
			t.Error(err)
		} else if got := fmt.Sprintf("%o %d %d", st.Mode, st.Uid, st.Gid); got != want {
			t.Errorf("%q is %s, want %s", name, got, want)
		}
	}
}
