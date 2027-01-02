// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// The edge keeps the pages of sites that want it (ADR-0032). When something
// changes behind a site by the agent's hand, it has the edge forget them, so
// that nobody sees the site as it was.

// emptyPages forgets the pages of all sites of an account.
func (s *sites) emptyPages(ctx context.Context, acct string) {
	if s.objects == nil {
		return
	}
	for _, o := range s.objects(site.Kind) {
		spec := o.GetSite()
		if spec.GetAccount() != acct || spec.GetPageCacheSeconds() == 0 || o.GetDeleted() {
			continue
		}
		if err := s.edge.EmptyAccountCache(ctx, spec.GetUid()); err != nil && s.log != nil {
			// They are gone by themselves once their time is over.
			s.log.Warn("cannot empty the page cache", "account", acct, "error", err)
		}
		return
	}
}

// changed forgets a site's pages if it was changed since it was applied last.
// The edge does so itself if the change shows in its routes. A new version of
// PHP does not.
func (s *sites) changed(ctx context.Context, obj *agentv1.DesiredObject) {
	s.mu.Lock()
	was, known := s.applied[obj.GetId()]
	if s.applied == nil {
		s.applied = map[string]int64{}
	}
	s.applied[obj.GetId()] = obj.GetGeneration()
	s.mu.Unlock()
	if !known || was == obj.GetGeneration() || obj.GetSite().GetPageCacheSeconds() == 0 {
		return
	}
	if err := s.edge.EmptyCache(ctx, obj.GetId()); err != nil && s.log != nil {
		s.log.Warn("cannot empty the page cache", "site", obj.GetSite().GetName(), "error", err)
	}
}

// emptyCache answers a person who wants a site's pages forgotten now.
func (s *sites) emptyCache(ctx context.Context, r *agentv1.EmptyPageCacheRequest) *agentv1.AgentResponse {
	found := false
	if s.objects != nil {
		for _, o := range s.objects(site.Kind) {
			found = found || o.GetId() == r.GetSiteId() && !o.GetDeleted()
		}
	}
	if !found {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "this server has no such site")
	}
	if err := s.edge.EmptyCache(ctx, r.GetSiteId()); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the edge did not empty the page cache: "+err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EmptyPageCache{EmptyPageCache: &agentv1.EmptyPageCacheResponse{}}}
}

// muPlugin is a must-use plugin that the agent keeps in some WordPresses.
type muPlugin struct {
	name, body string
	// wanted says whether a PHP site needs it.
	wanted func(spec *agentv1.SiteSpec) bool
}

// pagePlugin has the edge forget a WordPress site's pages when something changes.
var pagePlugin = muPlugin{"innkeeper-page-cache.php", webstack.PageCachePlugin, func(spec *agentv1.SiteSpec) bool { return spec.GetPageCacheSeconds() > 0 }}

// copyPlugin keeps a copy of a site from sending mail, and more (ADR-0087).
var copyPlugin = muPlugin{"innkeeper-copy.php", webstack.CopyPlugin, func(spec *agentv1.SiteSpec) bool { return spec.GetCopy() != nil }}

// ensurePlugins looks at the sites with a page cache, and at copies: WordPress may
// have come to one of them, or a plugin may be gone after an update was undone.
func (s *sites) ensurePlugins() {
	if s.objects == nil {
		return
	}
	held := restingAccounts(s.objects)
	for _, o := range s.objects(site.Kind) {
		spec, bad := siteOf(o)
		if bad != nil || o.GetDeleted() || held[spec.GetAccount()] || !pagePlugin.wanted(spec) && !copyPlugin.wanted(spec) {
			continue
		}
		if err := s.ensureCopyMark(spec); err != nil && s.log != nil {
			s.log.Warn("the mark of a copy", "account", spec.GetAccount(), "site", spec.GetName(), "error", err)
		}
		s.ensurePlugin(spec)
	}
}

// ensurePlugin puts our plugins into a PHP site's WordPress while it needs them,
// and takes them away when it no longer does. Without that for the page cache, the
// pages go when their time is over, and a copy got its own when it was made. So a
// mistake is only logged.
func (s *sites) ensurePlugin(spec *agentv1.SiteSpec) {
	for _, p := range []muPlugin{pagePlugin, copyPlugin} {
		if err := s.setPlugin(spec, p, spec.GetKind() == site.KindPHP && p.wanted(spec)); err != nil && s.log != nil {
			s.log.Warn("a plugin of ours for WordPress", "plugin", p.name, "account", spec.GetAccount(), "site", spec.GetName(), "error", err)
		}
	}
}

// setPlugin works in folders of the account's, as root. So it opens one after the
// other, and follows no link.
func (s *sites) setPlugin(spec *agentv1.SiteSpec, p muPlugin, wanted bool) error {
	open := func(at int, name string) (int, error) {
		return unix.Openat(at, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	}
	dir, err := unix.Open(filepath.Join(s.root, account.Home(spec.GetAccount())), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return nil //nolint:nilerr // no home yet, or no longer
	}
	defer func() { _ = unix.Close(dir) }()
	for _, name := range append(folderOf(spec), "wp-content") {
		next, err := open(dir, name)
		if err != nil {
			return nil //nolint:nilerr // no WordPress, or one whose folders are elsewhere
		}
		if name == "wp-content" {
			// Its neighbour tells a WordPress from other things with such a folder.
			var st unix.Stat_t
			if unix.Fstatat(dir, "wp-load.php", &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				_ = unix.Close(next)
				return nil
			}
		}
		_ = unix.Close(dir)
		dir = next
	}
	const folder = "mu-plugins"
	plugins, err := open(dir, folder)
	switch {
	case errors.Is(err, unix.ENOENT) && !wanted:
		return nil
	case errors.Is(err, unix.ENOENT):
		if plugins, err = s.ensureDir(dir, folder, 0o755, int(spec.GetUid()), int(spec.GetUid())); err != nil {
			return err
		}
	case err != nil:
		return fmt.Errorf("open %s: %w", folder, err)
	}
	defer func() { _ = unix.Close(plugins) }()
	ours, err := isFile(plugins, p.name, p.body)
	switch {
	case err != nil:
		return err
	case ours == wanted:
		return nil
	case !wanted:
		err := unix.Unlinkat(plugins, p.name, 0)
		if errors.Is(err, unix.ENOENT) {
			return nil // it was never there
		}
		return err
	}
	return s.writeFile(plugins, p.name, p.body, int(spec.GetUid()))
}

// isFile reports whether the file name in the open folder dir has that body.
func isFile(dir int, name, body string) (bool, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open %s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return false, err
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(len(body))+1))
	return string(b) == body, err
}

// writeFile writes a file of an account beside its place, then takes that.
func (s *sites) writeFile(dir int, name, body string, uid int) error {
	beside := "." + strings.TrimSuffix(name, path.Ext(name)) + ".new"
	_ = unix.Unlinkat(dir, beside, 0) // of an agent that was cut short
	fd, err := unix.Openat(dir, beside, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), beside)
	_, err = f.WriteString(body)
	err = errors.Join(err, s.fchown(fd, uid, uid), f.Chmod(0o644), f.Close())
	if err == nil {
		err = unix.Renameat(dir, beside, dir, name)
	}
	if err != nil {
		_ = unix.Unlinkat(dir, beside, 0)
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}
