// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	// The most read of each download.
	maxIndex   = 16 << 20
	maxSums    = 1 << 20
	maxTarball = 256 << 20
	// maxUnpacked and maxEntries bound what a release unpacks to.
	maxUnpacked = 1 << 30
	maxEntries  = 50000
)

var versionRE = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)$`)

// NodeArch is Node.js's name for this machine, or "".
func NodeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	}
	return ""
}

// ensureNode installs the newest release of a Node.js line, unless the line
// is there.
func (m *Manager) ensureNode(ctx context.Context, line string) error {
	if m.nodeVersion(line) != "" {
		return nil
	}
	_, err := m.installNode(ctx, line)
	return err
}

// UpdateNode installs the newest release of a Node.js line that is there,
// if it is newer, and reports whether the line moved to it. A failure
// leaves the line as it was.
func (m *Manager) UpdateNode(ctx context.Context, line string) (bool, error) {
	if _, _, err := Parse("node-" + line); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nodeVersion(line) == "" {
		return false, nil
	}
	return m.installNode(ctx, line)
}

// nodeVersion returns the release a line's link names, such as v22.24.0,
// if its node program is there.
func (m *Manager) nodeVersion(line string) string {
	target, err := os.Readlink(m.path(Dir + "/node-" + line))
	if err != nil || !m.exists(Dir+"/"+target+"/bin/node") {
		return ""
	}
	v, _, _ := strings.Cut(strings.TrimPrefix(target, "node-"), "-")
	if !versionRE.MatchString(v) {
		return ""
	}
	return v
}

// installNode installs the line's newest release, unless the release there
// is as new, and switches the line's link to it. It reports whether it
// switched.
func (m *Manager) installNode(ctx context.Context, line string) (bool, error) {
	if m.Arch == "" {
		return false, fmt.Errorf("no official build of Node.js is made for %s", runtime.GOARCH)
	}
	version, err := m.newestNode(ctx, line)
	if err != nil {
		return false, err
	}
	current := m.nodeVersion(line)
	if current != "" && !newer(version, current) {
		return false, nil // never back to an older release
	}
	sums, err := m.verifiedSums(ctx, version)
	if err != nil {
		return false, err
	}
	top := "node-" + version + "-linux-" + m.Arch
	want, ok := sums[top+".tar.gz"]
	if !ok {
		return false, fmt.Errorf("the signed sums of Node.js %s do not list %s.tar.gz", version, top)
	}
	if err := m.mkdirs(); err != nil {
		return false, err
	}
	dir := m.path(Dir)
	if !m.exists(Dir + "/" + top + "/bin/node") {
		if err := m.unpackNode(ctx, version, top, want); err != nil {
			return false, err
		}
	}
	// Switch the line's link at once: a rename replaces it.
	tmp := filepath.Join(dir, ".node-"+line+".link")
	_ = os.Remove(tmp)
	if err := os.Symlink(top, tmp); err != nil {
		return false, err
	}
	old, _ := os.Readlink(filepath.Join(dir, "node-"+line))
	if err := os.Rename(tmp, filepath.Join(dir, "node-"+line)); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	// The line's older releases go, but for the one just left: processes
	// still run from it until they restart.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "node-v"+line+".") && n != top && n != old {
			_ = os.RemoveAll(filepath.Join(dir, n))
		}
	}
	return true, nil
}

// newer reports whether version a is newer than b, both such as v22.24.0.
func newer(a, b string) bool {
	pa, pb := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return false
}

// get downloads a file of Node.js's releases, up to limit bytes.
func (m *Manager) get(ctx context.Context, name string, limit int64) ([]byte, error) {
	resp, err := m.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", name, limit)
	}
	return b, nil
}

func (m *Manager) open(ctx context.Context, name string) (*http.Response, error) {
	url := strings.TrimSuffix(m.NodeDist, "/") + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "innkeeper-agent")
	client := m.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return resp, nil
}

// newestNode returns the newest release of a line that has a build for this
// machine, from Node.js's index.
func (m *Manager) newestNode(ctx context.Context, line string) (string, error) {
	b, err := m.get(ctx, "index.json", maxIndex)
	if err != nil {
		return "", err
	}
	var index []struct {
		Version string   `json:"version"`
		Files   []string `json:"files"`
	}
	if err := json.Unmarshal(b, &index); err != nil {
		return "", fmt.Errorf("read the index of Node.js's releases: %w", err)
	}
	best := ""
	for _, r := range index {
		if versionRE.MatchString(r.Version) && strings.HasPrefix(r.Version, "v"+line+".") &&
			slices.Contains(r.Files, "linux-"+m.Arch) && (best == "" || newer(r.Version, best)) {
			best = r.Version
		}
	}
	if best == "" {
		return "", fmt.Errorf("the index of Node.js's releases lists none of line %s for linux-%s", line, m.Arch)
	}
	return best, nil
}

// verifiedSums downloads a release's SHASUMS256.txt and its signature, has
// gpgv check it against the pinned keys, and returns its sums by file.
func (m *Manager) verifiedSums(ctx context.Context, version string) (map[string]string, error) {
	sums, err := m.get(ctx, version+"/SHASUMS256.txt", maxSums)
	if err != nil {
		return nil, err
	}
	sig, err := m.get(ctx, version+"/SHASUMS256.txt.sig", maxSums)
	if err != nil {
		return nil, err
	}
	keys := m.Keys
	if keys == nil {
		keys = nodeReleasers
	}
	keyring, err := dearmor(keys)
	if err != nil {
		return nil, fmt.Errorf("the pinned Node.js keys: %w", err)
	}
	tmp, err := os.MkdirTemp("", "innkeeper-gpgv-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	files := map[string][]byte{"keyring.gpg": keyring, "SHASUMS256.txt": sums, "SHASUMS256.txt.sig": sig}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	gpgv := m.GPGV
	if gpgv == "" {
		gpgv = "gpgv"
	}
	// gpgv exits 0 only for a good signature by a key of the keyring.
	if err := m.Run.Run(ctx, nil, gpgv, "--homedir", tmp, "--keyring", filepath.Join(tmp, "keyring.gpg"),
		filepath.Join(tmp, "SHASUMS256.txt.sig"), filepath.Join(tmp, "SHASUMS256.txt")); err != nil {
		return nil, fmt.Errorf("the SHASUMS256.txt of Node.js %s is not signed by a pinned releaser's key: %w", version, err)
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && len(f[0]) == 64 {
			out[f[1]] = strings.ToLower(f[0])
		}
	}
	return out, nil
}

// unpackNode downloads a release's tarball, checks its sum, and unpacks it
// into Dir as top. Nothing is left half-way: it unpacks into a hidden
// folder, renamed when whole.
func (m *Manager) unpackNode(ctx context.Context, version, top, want string) error {
	dir := m.path(Dir)
	resp, err := m.open(ctx, version+"/"+top+".tar.gz")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxTarball+1))
	if err != nil {
		return fmt.Errorf("download %s.tar.gz: %w", top, err)
	}
	if n > maxTarball {
		return fmt.Errorf("download %s.tar.gz: larger than %d bytes", top, maxTarball)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s.tar.gz's SHA-256 is %s, not the signed %s", top, got, want)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, ".unpack-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := untar(f, tmp, top); err != nil {
		return fmt.Errorf("unpack %s.tar.gz: %w", top, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, top, "bin", "node")); err != nil {
		return fmt.Errorf("%s.tar.gz has no bin/node", top)
	}
	_ = os.RemoveAll(filepath.Join(dir, top))
	return os.Rename(filepath.Join(tmp, top), filepath.Join(dir, top))
}

// untar unpacks a gzipped tarball whose entries are all in the folder top,
// into dst. Files, folders and links only: no link that leads out of top,
// no setuid bit, nothing writable but by root.
func untar(r io.Reader, dst, top string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var total int64
	for entries := 0; ; entries++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if entries >= maxEntries {
			return errors.New("too many entries")
		}
		name := path.Clean(hdr.Name)
		if name != top && !strings.HasPrefix(name, top+"/") {
			return fmt.Errorf("%q is outside %s", hdr.Name, top)
		}
		target := filepath.Join(dst, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := mkdirMode(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += hdr.Size
			if total > maxUnpacked {
				return errors.New("it unpacks to more than 1 GiB")
			}
			if err := mkdirMode(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if hdr.Mode&0o111 != 0 {
				mode = 0o755
			}
			if err := writeFile(target, tr, hdr.Size, mode); err != nil {
				return err
			}
		case tar.TypeSymlink:
			resolved := path.Join(path.Dir(name), hdr.Linkname) //nolint:gosec // checked below to stay in top
			if path.IsAbs(hdr.Linkname) || (resolved != top && !strings.HasPrefix(resolved, top+"/")) {
				return fmt.Errorf("the link %q leads out of %s", hdr.Name, top)
			}
			if err := mkdirMode(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeXGlobalHeader:
		default:
			return fmt.Errorf("%q is of a type a release does not hold", hdr.Name)
		}
	}
}

// mkdirMode makes a folder and its parents with mode, whatever the umask.
func mkdirMode(p string, mode os.FileMode) error {
	if fi, err := os.Lstat(p); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a folder", p)
		}
		return nil
	}
	if err := mkdirMode(filepath.Dir(p), mode); err != nil {
		return err
	}
	if err := os.Mkdir(p, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return os.Chmod(p, mode)
}

func writeFile(p string, r io.Reader, size int64, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // a path checked to be in the release's folder
	if err != nil {
		return err
	}
	if _, err := io.CopyN(f, r, size); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// dearmor turns OpenPGP armored key blocks into the binary keyring that
// gpgv reads, checking each block's CRC-24. Text outside the blocks is
// left out.
func dearmor(armored []byte) ([]byte, error) {
	var out []byte
	blocks := 0
	lines := strings.Split(strings.ReplaceAll(string(armored), "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "-----BEGIN PGP PUBLIC KEY BLOCK-----" {
			continue
		}
		// Headers, then a blank line, then the data and its checksum.
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			if !strings.Contains(lines[i], ": ") {
				break // no headers: the data starts here
			}
		}
		if i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		var data, sum strings.Builder
		for ; i < len(lines); i++ {
			l := strings.TrimSpace(lines[i])
			if l == "-----END PGP PUBLIC KEY BLOCK-----" {
				break
			}
			if strings.HasPrefix(l, "=") {
				sum.WriteString(l[1:])
				continue
			}
			data.WriteString(l)
		}
		if i == len(lines) {
			return nil, errors.New("a key block has no end")
		}
		b, err := base64.StdEncoding.DecodeString(data.String())
		if err != nil {
			return nil, fmt.Errorf("a key block is not base64: %w", err)
		}
		if s := sum.String(); s != "" {
			want, err := base64.StdEncoding.DecodeString(s)
			var got [4]byte
			binary.BigEndian.PutUint32(got[:], crc24(b))
			if err != nil || !bytes.Equal(want, got[1:]) {
				return nil, errors.New("a key block's checksum does not match")
			}
		}
		out = append(out, b...)
		blocks++
	}
	if blocks == 0 {
		return nil, errors.New("no key block")
	}
	return out, nil
}

// crc24 is OpenPGP's armor checksum (RFC 4880, 6.1).
func crc24(b []byte) uint32 {
	crc := uint32(0xB704CE)
	for _, c := range b {
		crc ^= uint32(c) << 16
		for range 8 {
			crc <<= 1
			if crc&0x1000000 != 0 {
				crc ^= 0x1864CFB
			}
		}
	}
	return crc & 0xFFFFFF
}
