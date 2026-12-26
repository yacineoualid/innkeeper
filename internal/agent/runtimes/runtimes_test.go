// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var bg = context.Background()

// execRunner runs commands, with their output as the error.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", name, out)
	}
	return nil
}

func TestParse(t *testing.T) {
	for name, kind := range map[string]string{"node-22": "node", "node-26": "node", "python-3.12": "python", "php-8.4": "php"} {
		if k, _, err := Parse(name); err != nil || k != kind {
			t.Errorf("Parse(%q) = %q, %v", name, k, err)
		}
	}
	for _, name := range []string{"", "node", "node-18", "node-22/../x", "python-3.9", "php-5.6", "ruby-3"} {
		if _, _, err := Parse(name); err == nil {
			t.Errorf("Parse(%q) passed", name)
		}
	}
}

// TestPinnedKeys checks the pinned keys: they dearmor, and where gpg is
// installed, they are the keys of the fingerprints the file lists.
func TestPinnedKeys(t *testing.T) {
	keyring, err := dearmor(nodeReleasers)
	if err != nil {
		t.Fatal(err)
	}
	listed := regexp.MustCompile(`(?m)^  ([0-9A-F]{40})$`).FindAllStringSubmatch(string(nodeReleasers), -1)
	if len(listed) != 8 || strings.Count(string(nodeReleasers), "BEGIN PGP PUBLIC KEY BLOCK") != len(listed) {
		t.Fatalf("%d fingerprints listed", len(listed))
	}
	gpg := newGPG(t)
	path := filepath.Join(t.TempDir(), "keyring.gpg")
	if err := os.WriteFile(path, keyring, 0o600); err != nil {
		t.Fatal(err)
	}
	gpg.run(t, nil, "--import", path)
	out := gpg.run(t, nil, "--with-colons", "--list-keys")
	var primary []string
	lines := strings.Split(string(out), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "pub:") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "fpr:") {
			primary = append(primary, strings.Split(lines[i+1], ":")[9])
		}
	}
	for _, l := range listed {
		if !slices.Contains(primary, l[1]) {
			t.Errorf("%s is listed but not in the keys", l[1])
		}
	}
	if len(primary) != len(listed) {
		t.Errorf("%d keys, %d listed", len(primary), len(listed))
	}
}

func TestDearmorRefuses(t *testing.T) {
	block := string(nodeReleasers[strings.Index(string(nodeReleasers), "-----BEGIN"):])
	block = block[:strings.Index(block, "-----END PGP PUBLIC KEY BLOCK-----")+len("-----END PGP PUBLIC KEY BLOCK-----")]
	sum := regexp.MustCompile(`(?m)^=[A-Za-z0-9+/]{4}$`).FindString(block)
	for name, in := range map[string]string{
		"no block":     "just text",
		"no end":       strings.TrimSuffix(block, "-----END PGP PUBLIC KEY BLOCK-----"),
		"bad checksum": strings.Replace(block, sum, "=AAAA", 1),
	} {
		if name == "bad checksum" && sum == "" {
			continue // no checksum in this block
		}
		if _, err := dearmor([]byte(in)); err == nil {
			t.Errorf("%s: dearmored", name)
		}
	}
}

// gpgHome is a throwaway GnuPG home.
type gpgHome struct{ dir string }

func newGPG(t *testing.T) *gpgHome {
	t.Helper()
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg is not installed")
	}
	if _, err := exec.LookPath("gpgv"); err != nil {
		t.Skip("gpgv is not installed")
	}
	dir, err := os.MkdirTemp("", "gpg-") // short: gpg-agent's socket path is limited
	if err != nil {
		t.Fatal(err)
	}
	g := &gpgHome{dir: dir}
	t.Cleanup(func() {
		_ = exec.Command("gpgconf", "--homedir", dir, "--kill", "all").Run()
		_ = os.RemoveAll(dir)
	})
	return g
}

func (g *gpgHome) run(t *testing.T, stdin []byte, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("gpg", append([]string{"--homedir", g.dir, "--batch", "--yes", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("gpg %v: %v: %s", args, err, errs.String())
	}
	return out.Bytes()
}

// key makes a signing key and returns its armored public key.
func (g *gpgHome) key(t *testing.T, uid string) []byte {
	t.Helper()
	g.run(t, nil, "--quick-gen-key", uid, "ed25519", "sign", "never")
	return g.run(t, nil, "--armor", "--export", uid)
}

func (g *gpgHome) sign(t *testing.T, uid string, data []byte) []byte {
	t.Helper()
	return g.run(t, data, "--local-user", uid, "--detach-sign", "-o", "-")
}

// tarball makes a release's tarball, with extra entries.
func tarball(t *testing.T, top string, extra ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	node := []byte("#!/bin/sh\necho " + top + "\n")
	for _, h := range append([]*tar.Header{
		{Name: top + "/", Typeflag: tar.TypeDir, Mode: 0o775},
		{Name: top + "/bin/node", Typeflag: tar.TypeReg, Mode: 0o4777, Size: int64(len(node))},
		{Name: top + "/bin/npm", Typeflag: tar.TypeSymlink, Linkname: "../lib/node_modules/npm/bin/npm-cli.js"},
	}, extra...) {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Name == top+"/bin/node" {
			_, _ = tw.Write(node)
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

// nodeDist serves Node.js releases.
type nodeDist struct {
	mu       sync.Mutex
	files    map[string][]byte
	requests []string
}

func (d *nodeDist) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, r.URL.Path)
	b, ok := d.files[strings.TrimPrefix(r.URL.Path, "/dist/")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func (d *nodeDist) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	r := d.requests
	d.requests = nil
	return r
}

// release adds a release of Node.js, signed by uid, with its tarball.
func (d *nodeDist) release(t *testing.T, g *gpgHome, uid, version string, tgz []byte) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	file := "node-" + version + "-linux-x64.tar.gz"
	sum := sha256.Sum256(tgz)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + file + "\n" + strings.Repeat("0", 64) + "  node-" + version + ".pkg\n")
	d.files[version+"/"+file] = tgz
	d.files[version+"/SHASUMS256.txt"] = sums
	d.files[version+"/SHASUMS256.txt.sig"] = g.sign(t, uid, sums)
}

func (d *nodeDist) index(versions ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var entries []string
	for _, v := range versions {
		entries = append(entries, `{"version":"`+v+`","files":["linux-arm64","linux-x64","win-x64-msi"]}`)
	}
	d.files["index.json"] = []byte("[" + strings.Join(entries, ",") + "]")
}

func TestNode(t *testing.T) {
	old := syscall.Umask(0o077) // the agent's
	defer syscall.Umask(old)
	g := newGPG(t)
	releaser := g.key(t, "Releaser <releaser@example.invalid>")
	g.key(t, "Stranger <stranger@example.invalid>")
	dist := &nodeDist{files: map[string][]byte{}}
	srv := httptest.NewServer(dist)
	defer srv.Close()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	m := &Manager{
		Root: t.TempDir(), Ubuntu: true, Run: execRunner{}, HTTP: srv.Client(), NodeDist: srv.URL + "/dist",
		Arch: "x64", GPGV: "gpgv", Keys: releaser, Now: func() time.Time { return now },
	}
	dir := filepath.Join(m.Root, Dir)

	dist.release(t, g, "Releaser", "v22.1.0", tarball(t, "node-v22.1.0-linux-x64"))
	dist.release(t, g, "Releaser", "v24.0.0", tarball(t, "node-v24.0.0-linux-x64"))
	dist.index("v24.0.0", "v22.1.0", "v22.0.9")
	if err := m.Ensure(bg, "node-22"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "node-22")); err != nil || target != "node-v22.1.0-linux-x64" {
		t.Errorf("node-22 -> %q, %v", target, err)
	}
	// Root's and read-only to others, no setuid; the link inside stays.
	for p, want := range map[string]os.FileMode{
		"/opt/innkeeper": 0o755 | os.ModeDir, Dir: 0o755 | os.ModeDir, Dir + "/node-v22.1.0-linux-x64": 0o755 | os.ModeDir,
		Dir + "/node-v22.1.0-linux-x64/bin/node": 0o755,
	} {
		if fi, err := os.Stat(filepath.Join(m.Root, p)); err != nil || fi.Mode() != want {
			t.Errorf("%s: %v, %v; want %v", p, fi.Mode(), err, want)
		}
	}
	if l, err := os.Readlink(filepath.Join(dir, "node-v22.1.0-linux-x64/bin/npm")); err != nil || l != "../lib/node_modules/npm/bin/npm-cli.js" {
		t.Errorf("npm -> %q, %v", l, err)
	}
	if out, err := exec.Command(filepath.Join(m.Root, Bin("node-22"), "node")).Output(); err != nil || string(out) != "node-v22.1.0-linux-x64\n" {
		t.Errorf("node: %q, %v", out, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	dist.take()

	// There: no download.
	if err := m.Ensure(bg, "node-22"); err != nil || len(dist.take()) != 0 {
		t.Errorf("Ensure again: %v", err)
	}
	// The newest release is already there: nothing moves.
	if moved, err := m.UpdateNode(bg, "22"); moved || err != nil {
		t.Errorf("UpdateNode = %v, %v", moved, err)
	}
	// A line that is not there is not installed by an update.
	if moved, err := m.UpdateNode(bg, "26"); moved || err != nil || m.exists(Dir+"/node-26") {
		t.Errorf("UpdateNode(26) = %v, %v", moved, err)
	}

	// A newer release: the line moves; the release left stays for the
	// processes that run from it until they restart, the one before goes.
	dist.release(t, g, "Releaser", "v22.2.0", tarball(t, "node-v22.2.0-linux-x64"))
	dist.index("v22.2.0", "v22.1.0")
	if moved, err := m.UpdateNode(bg, "22"); !moved || err != nil {
		t.Fatalf("UpdateNode = %v, %v", moved, err)
	}
	dist.release(t, g, "Releaser", "v22.3.0", tarball(t, "node-v22.3.0-linux-x64"))
	dist.index("v22.3.0")
	if moved, err := m.UpdateNode(bg, "22"); !moved || err != nil {
		t.Fatalf("UpdateNode = %v, %v", moved, err)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"node-22", "node-v22.2.0-linux-x64", "node-v22.3.0-linux-x64"}) {
		t.Errorf("runtimes: %q", names)
	}
	// Never back to an older release, whatever the index says.
	dist.index("v22.1.0")
	if moved, _ := m.UpdateNode(bg, "22"); moved {
		t.Error("moved back to an older release")
	}

	// Signed by a key that is not pinned: refused, and the line stays.
	dist.release(t, g, "Stranger", "v22.4.0", tarball(t, "node-v22.4.0-linux-x64"))
	dist.index("v22.4.0")
	if moved, err := m.UpdateNode(bg, "22"); moved || err == nil || !strings.Contains(err.Error(), "not signed by a pinned releaser") {
		t.Errorf("unpinned signer: %v, %v", moved, err)
	}
	// A tarball that is not the one signed.
	dist.release(t, g, "Releaser", "v22.5.0", tarball(t, "node-v22.5.0-linux-x64"))
	dist.files["v22.5.0/node-v22.5.0-linux-x64.tar.gz"] = tarball(t, "node-v22.5.0-linux-x64", &tar.Header{Name: "node-v22.5.0-linux-x64/x", Typeflag: tar.TypeDir})
	dist.index("v22.5.0")
	if _, err := m.UpdateNode(bg, "22"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("another tarball: %v", err)
	}
	// Signed, but leading out of its folder.
	for name, h := range map[string]*tar.Header{
		"a file outside":   {Name: "node-v22.6.0-linux-x64/../../etc/passwd", Typeflag: tar.TypeReg},
		"a link outside":   {Name: "node-v22.6.0-linux-x64/bin/sh", Typeflag: tar.TypeSymlink, Linkname: "../../../../bin/sh"},
		"an absolute link": {Name: "node-v22.6.0-linux-x64/bin/sh", Typeflag: tar.TypeSymlink, Linkname: "/bin/sh"},
		"a device":         {Name: "node-v22.6.0-linux-x64/dev", Typeflag: tar.TypeChar},
	} {
		dist.release(t, g, "Releaser", "v22.6.0", tarball(t, "node-v22.6.0-linux-x64", h))
		dist.index("v22.6.0")
		if moved, err := m.UpdateNode(bg, "22"); moved || err == nil {
			t.Errorf("%s: %v, %v", name, moved, err)
		}
	}
	if target, _ := os.Readlink(filepath.Join(dir, "node-22")); target != "node-v22.3.0-linux-x64" {
		t.Errorf("node-22 -> %q after refusals", target)
	}
	if _, err := os.Stat(filepath.Join(m.Root, "etc/passwd")); err == nil {
		t.Error("a file was written outside the folder")
	}

	// A line that fails to install is not tried again for a while.
	dist.index("v22.3.0")
	if err := m.Ensure(bg, "node-24"); err == nil {
		t.Fatal("installed a line the index does not list")
	}
	dist.take()
	if err := m.Ensure(bg, "node-24"); err == nil || len(dist.take()) != 0 {
		t.Errorf("tried again at once: %v", err)
	}
	// The first refusals may be over soon. After several, it waits longer.
	for i, wait := range []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
		now = now.Add(wait - time.Second)
		if err := m.Ensure(bg, "node-24"); err == nil || len(dist.take()) != 0 {
			t.Errorf("tried again before %v had passed: %v", wait, err)
		}
		now = now.Add(time.Second)
		if err := m.Ensure(bg, "node-24"); err == nil || len(dist.take()) == 0 {
			t.Errorf("after refusal %d, not tried again when %v had passed: %v", i+1, wait, err)
		}
	}
	now = now.Add(10 * time.Minute)
	dist.index("v24.0.0")
	if err := m.Ensure(bg, "node-24"); err != nil {
		t.Errorf("once it is there: %v", err)
	}
}

// recorder records commands and runs a function for some.
type recorder struct {
	calls []string
	on    func(cmd string) error
}

func (r *recorder) Run(_ context.Context, _ []string, name string, args ...string) error {
	cmd := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, cmd)
	if r.on != nil {
		return r.on(cmd)
	}
	return nil
}

func TestPython(t *testing.T) {
	for _, ubuntu := range []bool{true, false} {
		root := t.TempDir()
		rec := &recorder{}
		rec.on = func(cmd string) error {
			if strings.Contains(cmd, " install ") {
				if err := os.MkdirAll(filepath.Join(root, "usr/bin"), 0o755); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(root, "usr/bin/python3.12"), nil, 0o755) //nolint:gosec // a stand-in program
			}
			return nil
		}
		m := &Manager{Root: root, Ubuntu: ubuntu, Run: rec}
		if err := m.Ensure(bg, "python-3.12"); err != nil {
			t.Fatal(err)
		}
		want := "dnf install -y -q --setopt=install_weak_deps=False python3.12 python3.12-pip"
		if ubuntu {
			want = "apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold python3.12 python3.12-venv"
		}
		if !slices.Equal(rec.calls, []string{want}) {
			t.Errorf("ubuntu %v: calls %q", ubuntu, rec.calls)
		}
		for _, l := range []string{"python", "python3", "python3.12"} {
			if target, err := os.Readlink(filepath.Join(root, Bin("python-3.12"), l)); err != nil || target != "/usr/bin/python3.12" {
				t.Errorf("%s -> %q, %v", l, target, err)
			}
		}
		rec.calls = nil
		if err := m.Ensure(bg, "python-3.12"); err != nil || len(rec.calls) != 0 {
			t.Errorf("again: %v, %q", err, rec.calls)
		}
	}

	// Ubuntu's lists are refreshed when an install fails.
	rec := &recorder{}
	tries := 0
	rec.on = func(cmd string) error {
		if strings.Contains(cmd, " install ") {
			if tries++; tries == 1 {
				return errors.New("E: Unable to locate package python3.12-venv")
			}
		}
		return nil
	}
	m := &Manager{Root: t.TempDir(), Ubuntu: true, Run: rec}
	err := m.Ensure(bg, "python-3.12")
	if len(rec.calls) != 3 || rec.calls[1] != "apt-get update -q" || err == nil || !strings.Contains(err.Error(), "is not there") {
		t.Errorf("calls %q, %v", rec.calls, err)
	}
}

func TestPHP(t *testing.T) {
	root := t.TempDir()
	var asked []string
	m := &Manager{Root: root, PHP: func(_ context.Context, v string) (string, error) {
		asked = append(asked, v)
		if v == "8.2" {
			return "", errors.New("no repository")
		}
		return "/opt/remi/php84/root/usr/bin/php", nil
	}}
	if err := m.Ensure(bg, "php-8.4"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(root, Bin("php-8.4"), "php")); err != nil || target != "/opt/remi/php84/root/usr/bin/php" {
		t.Errorf("php -> %q, %v", target, err)
	}
	if err := m.Ensure(bg, "php-8.2"); err == nil || !strings.Contains(err.Error(), "no repository") {
		t.Errorf("8.2: %v", err)
	}
	if !slices.Equal(asked, []string{"8.4", "8.2"}) {
		t.Errorf("asked %q", asked)
	}
}
