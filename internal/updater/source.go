// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/updater/signature"
	"github.com/yacineoualid/innkeeper/internal/updates/release"
)

// ConfigFile says where releases are and whose signatures count, if that is not
// GitHub and Sigstore: for a mirror, and for tests. What an update brings runs
// as root, so nobody else may write it.
const ConfigFile = "/etc/innkeeper/update.json"

// KeysCache is where Sigstore's public keys of today are kept.
const KeysCache = "/var/cache/innkeeper-update"

// Config is what ConfigFile may say.
type Config struct {
	// Releases is an address with a folder for each release's tag.
	Releases string `json:"releases"`
	// Keys is a file with the public keys of another Sigstore.
	Keys string `json:"keys"`
}

// ReadConfig reads a ConfigFile, which must be a user's: root, but for tests.
// Without one, it is empty.
func ReadConfig(name string, owner int) (Config, error) {
	var c Config
	b, err := readOwn(name, owner)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("read %s: %w", name, err)
	}
	if c.Keys != "" {
		if _, err := readOwn(c.Keys, owner); err != nil {
			return c, err
		}
	}
	return c, nil
}

// readOwn reads a file that nobody but its owner can have written.
func readOwn(name string, owner int) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) //nolint:gosec // named by root
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || int(st.Uid) != owner || fi.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s must be a file that belongs to root and that nobody else can write", name)
	}
	return io.ReadAll(io.LimitReader(f, signature.MaxBytes))
}

// VerificationKeys are the keys that a config wants, or Sigstore's.
func (c Config) VerificationKeys(cache string) []signature.Keys {
	if c.Keys != "" {
		return signature.Given(c.Keys)
	}
	return signature.Sigstore(cache)
}

// The files of a release that an update needs besides the packages.
const installer = "install.sh"

const (
	// maxPackage is more than any package has.
	maxPackage = 512 << 20
	// fetchTimeout is how long one file may take.
	fetchTimeout = 10 * time.Minute
)

// Source is where releases come from.
type Source struct {
	base   string
	keys   []signature.Keys
	client *http.Client
	// file is the pattern of a package's file name.
	file func(pkg string) string
	// retry is how long it waits before it asks again.
	retry time.Duration
}

// NewSource returns where a config says that releases come from. The kind of
// package, and the processor's name in it, are the server's.
func NewSource(c Config, cache string, file func(pkg string) string) *Source {
	base := "https://github.com/" + release.Repository + "/releases/download"
	if c.Releases != "" {
		base = strings.TrimRight(c.Releases, "/")
	}
	return &Source{base: base, keys: c.VerificationKeys(cache), file: file, retry: 3 * time.Second, client: &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("the redirect leaves HTTPS")
			}
			return nil
		},
	}}
}

// Fetch loads what an update needs of a release into a folder, and returns the
// names of the packages' files. Only files that Innkeeper's release workflow
// signed for this version are in the folder then.
func (s *Source) Fetch(ctx context.Context, v, dir string, packages []string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // apt reads packages as its own user
		return nil, err
	}
	var sums, bundle []byte
	for name, to := range map[string]*[]byte{signature.Sums: &sums, signature.Bundle: &bundle} {
		var b bytes.Buffer
		if err := s.get(ctx, v, name, &b, signature.MaxBytes); err != nil {
			return nil, err
		}
		*to = b.Bytes()
	}
	if err := signature.Check(sums, bundle, v, s.keys); err != nil {
		return nil, err
	}
	listed := parseSums(sums)
	var files []string
	for _, pkg := range packages {
		pattern, found := s.file(pkg), ""
		for name := range listed {
			if ok, err := path.Match(pattern, name); err == nil && ok {
				if found != "" {
					return nil, fmt.Errorf("the release %s has several files like %s", v, pattern)
				}
				found = name
			}
		}
		if found == "" {
			return nil, fmt.Errorf("the release %s has no file like %s", v, pattern)
		}
		files = append(files, found)
	}
	for _, name := range append([]string{installer, release.File}, files...) {
		if err := s.fetch(ctx, v, name, listed[name], dir); err != nil {
			return nil, err
		}
	}
	// Last, for the installer to look at them too.
	for name, b := range map[string][]byte{signature.Sums: sums, signature.Bundle: bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil { //nolint:gosec // public
			return nil, err
		}
	}
	return files, nil
}

// fetch loads a file, unless it is there already.
func (s *Source) fetch(ctx context.Context, v, name, sum, dir string) error {
	if sum == "" {
		return fmt.Errorf("the release %s has no %s", v, name)
	}
	at := filepath.Join(dir, name)
	if have, err := sumOf(at); err == nil && have == sum {
		return nil
	}
	f, err := os.CreateTemp(dir, ".loading-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	h := sha256.New()
	err = s.get(ctx, v, name, &file{f, h}, maxPackage)
	if err = errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s of the release %s is not the file that was signed", name, v)
	}
	return os.Rename(f.Name(), at)
}

// file is what is loaded, with its checksum; it can begin anew.
type file struct {
	f *os.File
	h interface {
		io.Writer
		Reset()
	}
}

func (f *file) Write(b []byte) (int, error) {
	_, _ = f.h.Write(b)
	return f.f.Write(b)
}

func (f *file) Reset() {
	f.h.Reset()
	_, _ = f.f.Seek(0, io.SeekStart)
	_ = f.f.Truncate(0)
}

// get loads a file of a release, with three attempts.
func (s *Source) get(ctx context.Context, v, name string, to interface {
	io.Writer
	Reset()
}, limit int64,
) error {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.retry):
			}
		}
		to.Reset()
		var again bool
		if again, err = s.once(ctx, v, name, to, limit); err == nil || !again || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("load %s of the release %s: %w", name, v, err)
	}
	return nil
}

func (s *Source) once(ctx context.Context, v, name string, to io.Writer, limit int64) (again bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/v"+v+"/"+name, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "Innkeeper")
	resp, err := s.client.Do(req)
	if err != nil {
		return true, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	n, err := io.Copy(to, io.LimitReader(resp.Body, limit+1))
	if err == nil && n > limit {
		return false, errors.New("it is far too large")
	}
	return true, err
}

// parseSums reads what sha256sum prints: file names to checksums.
func parseSums(b []byte) map[string]string {
	out := map[string]string{}
	for sc := bufio.NewScanner(bytes.NewReader(b)); sc.Scan(); {
		sum, name, ok := strings.Cut(sc.Text(), " ")
		name = strings.TrimLeft(name, " *")
		if raw, err := hex.DecodeString(sum); ok && err == nil && len(raw) == sha256.Size && name == path.Base(name) && !strings.HasPrefix(name, ".") {
			out[name] = strings.ToLower(sum)
		}
	}
	return out
}

func sumOf(name string) (string, error) {
	f, err := os.Open(name) //nolint:gosec // in a folder of ours
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
