// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"bytes"
	"cmp"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Tools that the agent downloads: two in PHP that installing apps needs
// (ADR-0027), and restic, which makes backups (ADR-0028). The agent pins a
// release of each by its SHA-256, which was checked against the project's
// signature when it was chosen. A new one comes with a release of Innkeeper.
const (
	// WP-CLI is WordPress's command-line tool.
	wpCLIVersion = "3.0.1"
	wpCLISum     = "9fa301a5a49818abc77f5a0c70656978487cefc53150c1abc3ac2562d733a161"
	wpCLIURL     = "https://github.com/wp-cli/wp-cli/releases/download/v" + wpCLIVersion + "/wp-cli-" + wpCLIVersion + ".phar"
	// Composer gets PHP packages, Laravel among them.
	composerVersion = "2.11.4"
	composerSum     = "564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de"
	composerURL     = "https://getcomposer.org/download/" + composerVersion + "/composer.phar"
	// restic is a program for each kind of processor, compressed.
	resticVersion = "0.20.0"
	resticURL     = "https://github.com/restic/restic/releases/download/v" + resticVersion + "/restic_" + resticVersion + "_linux_"
	// maxTool is more than any of them is large.
	maxTool = 64 << 20
	// toolTimeout is how long a download may take: the agent does nothing
	// else meanwhile.
	toolTimeout = 2 * time.Minute
)

// Where the accounts find the tools, which PHP runs.
const (
	WPCLI    = Dir + "/wp-cli-" + wpCLIVersion + ".phar"
	Composer = Dir + "/composer-" + composerVersion + ".phar"
)

// Restic is where backups find it. The accounts have no use for it.
const Restic = "/opt/innkeeper/tools/restic-" + resticVersion

// pinned is a file that is downloaded, and known by its checksum.
type pinned struct {
	url, sum string
	// packed is the checksum of what is downloaded, if that is the file
	// compressed with bzip2.
	packed string
	mode   os.FileMode
}

var tools = map[string]pinned{
	WPCLI:    {url: wpCLIURL, sum: wpCLISum, mode: 0o644},
	Composer: {url: composerURL, sum: composerSum, mode: 0o644},
	Restic:   resticBuilds[runtime.GOARCH],
}

var resticBuilds = map[string]pinned{
	"amd64": {
		url: resticURL + "amd64.bz2", mode: 0o755,
		packed: "0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7",
		sum:    "c109579d3a1a4d26094bef5400ac5645fceb1043414c05f51b8fb48272001c72",
	},
	"arm64": {
		url: resticURL + "arm64.bz2", mode: 0o755,
		packed: "1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef",
		sum:    "763416877dfa22cd26ac032b9cf45ea3f3363c6dad1070fa97044e4b7cf90e7b",
	},
}

// EnsureTool puts a tool in place, where only root can change it.
func (m *Manager) EnsureTool(ctx context.Context, tool string) error {
	from, ok := tools[tool]
	if t, replaced := m.tools[tool]; replaced {
		from, ok = t, true
	}
	if !ok || from.url == "" {
		return fmt.Errorf("%s is no tool of this agent on this kind of processor", tool)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dst := m.path(tool)
	if b, err := os.ReadFile(dst); err == nil && sumOf(b) == from.sum { //nolint:gosec // a fixed path
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	b, err := m.download(ctx, from.url, maxTool)
	if err != nil {
		return err
	}
	if from.packed != "" {
		if got := sumOf(b); got != from.packed {
			return fmt.Errorf("%s has the SHA-256 %s, not the one that this agent knows", from.url, got)
		}
		if b, err = io.ReadAll(io.LimitReader(bzip2.NewReader(bytes.NewReader(b)), maxTool)); err != nil {
			return fmt.Errorf("unpack %s: %w", from.url, err)
		}
	}
	if got := sumOf(b); got != from.sum {
		return fmt.Errorf("%s has the SHA-256 %s, not the one that this agent knows", from.url, got)
	}
	if err := m.mkdirs(); err != nil {
		return err
	}
	if dir := filepath.Dir(dst); dir != m.path(Dir) {
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // programs that others run
			return err
		}
		if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // whatever the umask
			return err
		}
	}
	tmp := filepath.Join(filepath.Dir(dst), ".tool.new")
	_ = os.Remove(tmp)
	if err := writeFile(tmp, bytes.NewReader(b), int64(len(b)), cmp.Or(from.mode, 0o644)); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func sumOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// download reads what is at a URL, up to limit bytes.
func (m *Manager) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	resp, err := m.request(ctx, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", url, limit)
	}
	return b, nil
}

// request asks for a URL and returns its answer, if it is a good one.
func (m *Manager) request(ctx context.Context, url string) (*http.Response, error) {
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
