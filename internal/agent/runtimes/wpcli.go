// SPDX-License-Identifier: AGPL-3.0-only

package runtimes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// WP-CLI, WordPress's command-line tool (ADR-0027, decision 5). The agent
// pins a release by its SHA-256, which was checked against the project's
// signature when it was chosen. A new one comes with a release of Innkeeper.
const (
	wpCLIVersion = "3.0.1"
	wpCLISum     = "9fa301a5a49818abc77f5a0c70656978487cefc53150c1abc3ac2562d733a161"
	wpCLIURL     = "https://github.com/wp-cli/wp-cli/releases/download/v" + wpCLIVersion + "/wp-cli-" + wpCLIVersion + ".phar"
	// maxWPCLI is more than the program is large.
	maxWPCLI = 32 << 20
	// wpCLITimeout is how long its download may take: the agent does nothing
	// else meanwhile.
	wpCLITimeout = 2 * time.Minute
)

// WPCLI is where the accounts find WP-CLI, which PHP runs.
const WPCLI = Dir + "/wp-cli-" + wpCLIVersion + ".phar"

// pinned is a file that is downloaded, and known by its checksum.
type pinned struct{ url, sum string }

// EnsureWPCLI puts WP-CLI in place, where only root can change it.
func (m *Manager) EnsureWPCLI(ctx context.Context) error {
	from := pinned{wpCLIURL, wpCLISum}
	if m.wpCLI != nil {
		from = *m.wpCLI
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dst := m.path(WPCLI)
	if b, err := os.ReadFile(dst); err == nil && sumOf(b) == from.sum { //nolint:gosec // a fixed path
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, wpCLITimeout)
	defer cancel()
	b, err := m.download(ctx, from.url, maxWPCLI)
	if err != nil {
		return err
	}
	if got := sumOf(b); got != from.sum {
		return fmt.Errorf("%s has the SHA-256 %s, not the one that this agent knows", from.url, got)
	}
	if err := m.mkdirs(); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(dst), ".wp-cli.new")
	_ = os.Remove(tmp)
	if err := writeFile(tmp, bytes.NewReader(b), int64(len(b)), 0o644); err != nil {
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
