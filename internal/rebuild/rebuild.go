// SPDX-License-Identifier: AGPL-3.0-only

// Package rebuild is `innkeeper-core restore` (ADR-0028, decision 11): it puts
// Innkeeper itself back from its backup, on a new server or on the one that it
// was on. The projects that are not on the server come back after that, from
// their own backups: package backups sees to those.
//
// It runs as root, but leaves what does not need that to others: restic runs in
// the agent's sandbox, and the database is put back as the control plane's own
// user (System.Database).
package rebuild

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/backups"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Options are what the administrator said.
type Options struct {
	// Kit is the recovery kit, as far as it was given.
	Kit ownbackup.Kit
	// Address is Innkeeper's own repository, or the directory that has the
	// backups, if that is another than the kit says.
	Address string
	// Region, AccessKeyID and Secret are a bucket's.
	Region, AccessKeyID, Secret string
	// PanelCert and PanelKey are files with a new certificate for the panel.
	PanelCert, PanelKey string
	// Yes goes on without asking.
	Yes bool
	// WithoutCopy replaces the database even if it cannot be copied first.
	WithoutCopy bool
	// KeyFile has the control plane's key, EnvFile its settings, DatabaseURL
	// names its database, and AgentListen is where servers reach it: all of
	// them as this server is set up now.
	KeyFile, EnvFile, DatabaseURL, AgentListen string
}

// Order is what System.Database does.
type Order struct {
	// Dump is the database's copy, and Copies the folder for one of what is
	// there now.
	Dump        string          `json:"dump"`
	Copies      string          `json:"copies"`
	WithoutCopy bool            `json:"without_copy,omitempty"`
	Rebuild     backups.Rebuild `json:"rebuild"`
}

// Done is what came of an Order.
type Done struct {
	// Copy is the copy of what was there before; empty if there was nothing.
	Copy string `json:"copy"`
	// Replaced says that the database is no longer what it was, whatever
	// happened then.
	Replaced bool `json:"replaced"`
	// Identity is the server's new one; without a key if it keeps what it has.
	Identity  ownbackup.Identity         `json:"identity"`
	Projects  []backups.ReturningProject `json:"projects"`
	Addresses [][2]string                `json:"addresses"`
	Servers   []string                   `json:"servers"`
	// BillingHeld says that bills came by themselves, and no longer do.
	BillingHeld bool `json:"billing_held,omitempty"`
}

// Reader reads backups; *backup.Host is one.
type Reader interface {
	EnsureTool(ctx context.Context) error
	Snapshots(ctx context.Context, src backup.Source) ([]backup.Snapshot, error)
	HasBackups(dir string) bool
	// Folder writes a folder of a backup as a tar archive.
	Folder(ctx context.Context, src backup.Source, name string, w io.Writer) error
}

// System is the server, as far as others do the work.
type System interface {
	// Look says what is on the server, and TakeIdentity makes it a node.
	Look(ctx context.Context) (ownbackup.Present, error)
	TakeIdentity(ctx context.Context, id ownbackup.Identity) error
	// Database puts the database back.
	Database(ctx context.Context, o Order) (Done, error)
	// Owner is the control plane's user.
	Owner() (uid, gid int, err error)
	Chown(name string, uid, gid int) error
	Systemctl(ctx context.Context, args ...string) error
	// Addresses are the server's own.
	Addresses() []netip.Addr
	// Answers reports whether something listens on a port of the server.
	Answers(ctx context.Context, port string) bool
}

// Command is one run.
type Command struct {
	Options
	Reader Reader
	System System
	// Root is where the file system starts: "/" on a server.
	Root string
	Out  io.Writer
	// Ask asks the administrator; hidden does not show what is typed. nil if
	// nobody is there.
	Ask func(question string, hidden bool) (string, error)
	// Newest is the newest version of the database that this Innkeeper knows;
	// 0 for this program's.
	Newest int64
	// Version is this Innkeeper's.
	Version string

	saying sync.Mutex

	place ownbackup.Place
	id    string // the repository's
	key   string
	about ownbackup.Installation
}

// workDir has what was read from the backup while the command runs: every
// secret of the installation.
const workDir = "/var/lib/innkeeper/rebuild"

// The control plane's settings.
const settingsDir = "/etc/innkeeper"

// Plan is what a restore will do.
type plan struct {
	order Order
	// fresh says that the server gets the settings of the backup.
	fresh bool
	// returning are the projects that are not on the server, and staying those
	// that are.
	returning []returning
	staying   []string
	// others are servers that are part of the installation too.
	others int
}

type returning struct {
	name string
	// at is the newest backup's time; not set if there is none, or problem says
	// why it is not known.
	at      time.Time
	problem string
}

func (c *Command) path(name string) string { return filepath.Join(c.Root, name) }

func (c *Command) say(format string, args ...any) {
	c.saying.Lock()
	defer c.saying.Unlock()
	fmt.Fprintf(c.Out, format+"\n", args...)
}

// errStopped is returned when the administrator does not want to go on.
var errStopped = errors.New("nothing was changed")

// Run puts Innkeeper back, and returns once it runs again. It can be stopped
// until it begins to change something.
func (c *Command) Run(ctx context.Context) error {
	work := c.path(workDir)
	defer func() { _ = os.RemoveAll(work) }()
	p, err := c.prepare(ctx, work)
	if ctx.Err() != nil {
		return errStopped
	}
	if err != nil {
		return err
	}
	// It takes moments, and half of it is of no use to anybody.
	said := make(chan struct{})
	quiet := context.AfterFunc(ctx, func() {
		defer close(said)
		c.say("This must not stop half-way: it goes on until Innkeeper runs again …")
	})
	defer func() {
		if !quiet() {
			<-said // or it would come after the end
		}
	}()
	return c.apply(context.WithoutCancel(ctx), work, p)
}

// prepare reads the backup into the folder work, makes the plan, and asks
// whether it may be done.
func (c *Command) prepare(ctx context.Context, work string) (*plan, error) {
	if err := c.locate(); err != nil {
		return nil, err
	}
	c.say("Reading Innkeeper's own backup, in %s …", c.place)
	if err := c.Reader.EnsureTool(ctx); err != nil {
		return nil, err
	}
	src := c.source(backup.Own, c.id, c.key)
	list, err := c.Reader.Snapshots(ctx, src)
	if err != nil {
		if strings.Contains(err.Error(), "another password") {
			err = errors.New("the recovery key does not open the backup: is it from another installation's kit?")
		}
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("there is no backup of Innkeeper itself")
	}
	src.Snapshot = list[0].ID
	if err := os.RemoveAll(work); err != nil {
		return nil, err
	}
	if err := c.fetch(ctx, src, work); err != nil {
		return nil, err
	}
	p, err := c.plan(ctx, work, list)
	if err != nil {
		return nil, err
	}
	return p, c.confirm(p)
}

// locate finds out where the backup is, and what opens it.
func (c *Command) locate() error {
	key := c.Kit.Key
	if key == "" {
		typed, err := c.ask("Recovery key", false, "the recovery key: give the recovery kit with --kit")
		if err != nil {
			return err
		}
		if key, err = ownbackup.ParseKey(typed); err != nil {
			return err
		}
	}
	c.key = key
	address := cmp.Or(c.Address, c.Kit.Repository)
	if address == "" {
		var err error
		if address, err = c.ask("Where Innkeeper's own backup is, as the recovery kit has it", false, "where the backup is: give the recovery kit with --kit, or --repository"); err != nil {
			return err
		}
	}
	err := c.find(address)
	if errors.Is(err, errElsewhere) && c.Address == "" && c.Ask != nil {
		c.say("The backups were in %s, which is not on this server.", strings.TrimSuffix(address, "/"+ownbackup.Folder(c.id)))
		if address, err = c.Ask("The directory that has them now, such as where their disk is mounted", false); err != nil {
			return err
		}
		err = c.find(strings.TrimSpace(address))
	}
	if err != nil {
		return err
	}
	if !c.place.InBucket() {
		return nil
	}
	c.Region = cmp.Or(c.Region, c.Kit.Region)
	c.AccessKeyID = cmp.Or(c.AccessKeyID, c.Kit.AccessKeyID)
	if c.AccessKeyID == "" {
		if c.AccessKeyID, err = c.ask("Access key ID of the bucket", false, "the bucket's access key: give it with --s3-access-key"); err != nil {
			return err
		}
	}
	if c.Secret == "" {
		c.Secret, err = c.ask("Secret key of the access key "+c.AccessKeyID, true, "the secret key of the access key "+c.AccessKeyID+": give a file that has it with --s3-secret-file")
	}
	return err
}

func (c *Command) ask(question string, hidden bool, missing string) (string, error) {
	if c.Ask == nil {
		return "", errors.New("missing: " + missing)
	}
	s, err := c.Ask(question, hidden)
	if s = strings.TrimSpace(s); err == nil && s == "" {
		err = errors.New("missing: " + missing)
	}
	return s, err
}

// errElsewhere says that a directory with backups is not on the server.
var errElsewhere = errors.New("is not on this server: mount its disk, or name the directory that has the backups now with --repository")

// find takes an address, or a directory that has backups.
func (c *Command) find(address string) error {
	place, id, err := ownbackup.ParseAddress(address)
	if err == nil {
		c.place, c.id = place, id
		if !place.InBucket() && !isDir(c.path(filepath.Join(place.Directory, ownbackup.Folder(id)))) {
			return fmt.Errorf("%s %w", place.Directory, errElsewhere)
		}
		return nil
	}
	dir := filepath.Clean(address)
	if !filepath.IsAbs(dir) {
		return err
	}
	found, _ := filepath.Glob(c.path(filepath.Join(dir, ownbackup.Folder("*"))))
	var ids []string
	for _, f := range found {
		if u, err := uuid.Parse(filepath.Base(f)); err == nil && isDir(f) {
			ids = append(ids, u.String())
		}
	}
	// The one of the kit, or the only one.
	if _, own, err := ownbackup.ParseAddress(c.Kit.Repository); err == nil && slices.Contains(ids, own) {
		ids = []string{own}
	}
	switch len(ids) {
	case 0:
		return fmt.Errorf("%s has no backup of Innkeeper itself", dir)
	case 1:
		c.place, c.id = ownbackup.Place{Directory: dir}, ids[0]
		return nil
	}
	return fmt.Errorf("%s has the backups of several installations: name one, such as %s", dir, filepath.Join(dir, ownbackup.Folder(ids[0])))
}

func isDir(name string) bool {
	fi, err := os.Stat(name)
	return err == nil && fi.IsDir()
}

func (c *Command) source(account, repository, password string) backup.Source {
	src := backup.Source{Account: account, Repository: repository, Password: password, Place: backup.Place{Directory: c.place.Directory}}
	if c.place.InBucket() {
		src.Place = backup.Place{S3: &backup.S3{Endpoint: c.place.Endpoint, Region: c.Region, Bucket: c.place.Bucket, KeyID: c.AccessKeyID, Key: c.Secret}}
	}
	return src
}

func readJSON(name string, into any) error {
	b, err := os.ReadFile(name) //nolint:gosec // the command's own folder
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	if err != nil {
		return fmt.Errorf("the backup's %s: %w", filepath.Base(name), err)
	}
	return nil
}

// plan compares the backup with the server. It changes nothing.
func (c *Command) plan(ctx context.Context, work string, own []backup.Snapshot) (*plan, error) {
	if err := readJSON(filepath.Join(work, ownbackup.InstallationFile), &c.about); err != nil {
		return nil, err
	}
	newest := c.Newest
	if newest == 0 {
		var err error
		if newest, err = store.Newest(); err != nil {
			return nil, err
		}
	}
	if c.about.Format > ownbackup.Format || c.about.Database > newest {
		return nil, fmt.Errorf("the backup is of Innkeeper %s, which is newer than the one on this server, %s: install that version or a later one first", c.about.Innkeeper, c.Version)
	}
	here, err := c.System.Look(ctx)
	if err != nil {
		return nil, fmt.Errorf("look what is on this server: %w", err)
	}
	server, err := uuid.Parse(c.about.ServerID)
	if err != nil {
		return nil, fmt.Errorf("the backup does not say which server it is of: %w", err)
	}
	backupID, err := uuid.Parse(own[0].Backup)
	if err != nil {
		return nil, err
	}
	repository, err := uuid.Parse(c.id)
	if err != nil {
		return nil, err
	}
	p := &plan{order: Order{
		Dump: filepath.Join(work, ownbackup.DatabaseFile), Copies: filepath.Join(filepath.Dir(c.KeyFile), "copies"), WithoutCopy: c.WithoutCopy,
		Rebuild: backups.Rebuild{
			Server: server, Repository: repository, Place: c.place, Region: c.Region, AccessKeyID: c.AccessKeyID, Secret: c.Secret,
			Backup: backupID, Own: found(own), Addresses: c.System.Addresses(),
		},
	}}
	missing, err := c.compare(here, p)
	if err != nil {
		return nil, err
	}
	r := &p.order.Rebuild
	r.New = here.NodeID != c.about.ServerID
	r.Certificate = here.Certificate
	p.fresh = r.New
	if err := c.projects(ctx, work, missing, p); err != nil {
		return nil, err
	}
	if p.fresh {
		return p, c.checkPanel(work)
	}
	return p, nil
}

// compare finds the server's projects that are on it, and returns those that are
// not.
func (c *Command) compare(here ownbackup.Present, p *plan) ([]ownbackup.Project, error) {
	var missing []ownbackup.Project
	known := map[string]bool{}
	servers := map[string]bool{}
	for _, project := range c.about.Projects {
		if project.ServerID != c.about.ServerID {
			servers[project.ServerID] = true
			continue
		}
		is := false
		for _, a := range here.Accounts {
			same := a.Name == project.Name && a.UID == project.UID
			if !same && (a.Name == project.Name || a.UID == project.UID) {
				return nil, fmt.Errorf("the user %s of this server (number %d) stands in the way of the project %s (number %d): use another server", a.Name, a.UID, project.Name, project.UID)
			}
			if same {
				known[a.Name] = true
				is = !a.Held
			}
		}
		if !is {
			missing = append(missing, project)
			continue
		}
		id, err := uuid.Parse(project.ID)
		if err != nil {
			return nil, err
		}
		p.order.Rebuild.Here = append(p.order.Rebuild.Here, id)
		p.staying = append(p.staying, project.Name)
	}
	p.others = len(servers)
	if here.NodeID != c.about.ServerID && len(here.Accounts) > 0 {
		var names []string
		for _, a := range here.Accounts {
			names = append(names, a.Name)
		}
		return nil, fmt.Errorf("this server has projects of another installation (%s): use a server that has none", strings.Join(names, ", "))
	}
	return missing, nil
}

func found(list []backup.Snapshot) []backups.FoundBackup {
	out := make([]backups.FoundBackup, 0, len(list))
	for _, s := range list {
		if id, err := uuid.Parse(s.Backup); err == nil {
			out = append(out, backups.FoundBackup{
				ID: id, Snapshot: s.ID, Nightly: s.Nightly, BeforeRestore: s.BeforeRestore, At: s.At, EndedAt: s.EndedAt, Files: s.Files, Bytes: s.Bytes, Added: s.Added,
			})
		}
	}
	return out
}

// atOnce is how many repositories are looked into at a time.
const atOnce = 4

// projects looks into the repositories of the projects: there may be later
// backups than Innkeeper's own knows.
func (c *Command) projects(ctx context.Context, work string, missing []ownbackup.Project, p *plan) error {
	var list ownbackup.Repositories
	if err := readJSON(filepath.Join(work, ownbackup.RepositoriesFile), &list); err != nil {
		return err
	}
	// Their addresses are from the time of the backup, as is this one.
	was, _, err := ownbackup.ParseAddress(c.about.Repository)
	if err != nil {
		return fmt.Errorf("the backup does not say where it was: %w", err)
	}
	r := &p.order.Rebuild
	r.Projects = map[uuid.UUID][]backups.FoundBackup{}
	problems := map[string]string{}
	elsewhere := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	for _, repo := range list.Repositories {
		place, id, err := ownbackup.ParseProjectAddress(repo.Repository)
		if err != nil || repo.Removed {
			continue
		}
		if place != was {
			if !place.InBucket() && c.Reader.HasBackups(place.Directory) && !slices.Contains(r.Directories, place.Directory) {
				r.Directories = append(r.Directories, place.Directory)
			}
			mu.Lock()
			elsewhere[repo.ProjectID] = elsewhere[repo.ProjectID] || place.InBucket() || slices.Contains(r.Directories, place.Directory)
			mu.Unlock()
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			got, err := c.Reader.Snapshots(ctx, c.source(repo.Project, id, repo.Password))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				problems[repo.ProjectID] = err.Error()
				return
			}
			if u, err := uuid.Parse(id); err == nil {
				r.Projects[u] = found(got)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, m := range missing {
		one := returning{name: m.Name, problem: problems[m.ID]}
		if u, err := uuid.Parse(m.ID); err == nil && len(r.Projects[u]) > 0 {
			one.at = r.Projects[u][0].At
		}
		if one.at.IsZero() && one.problem == "" && elsewhere[m.ID] {
			one.problem = "from a place that it was backed up to before"
		}
		p.returning = append(p.returning, one)
	}
	return nil
}

// showTime is how times are written for people.
const showTime = "2 January 2006, 15:04"

func (c *Command) confirm(p *plan) error {
	made := p.order.Rebuild.Own[0].At.Local().Format(showTime)
	c.say("")
	c.say("Innkeeper    %s", c.about.PublicURL)
	c.say("As it was    on %s, on the server %s", made, c.about.Server)
	c.say("")
	if len(p.returning) > 0 {
		c.say("These projects are not on this server. They come back, each from its newest backup:")
		c.say("")
		width := 0
		for _, r := range p.returning {
			width = max(width, len(r.name))
		}
		for _, r := range p.returning {
			from := r.at.Local().Format(showTime)
			switch {
			case r.problem != "":
				from = r.problem
			case r.at.IsZero():
				from = "there is no backup of it that can be opened: it comes back empty, and stays closed"
			}
			c.say("  %-*s  %s", width, r.name, from)
		}
		c.say("")
	}
	if len(p.staying) > 0 {
		c.say("These are on this server, and stay as they are: %s", strings.Join(p.staying, ", "))
		c.say("")
	}
	c.say("What was changed in Innkeeper after that is lost. Whoever lost their access since then has it again: look at Settings → Staff.")
	if p.fresh {
		c.say("What this server has of Innkeeper now, such as its administrator, is replaced.")
		c.say("Make sure that the old server is off, and stays off: two must not use the same backups.")
	}
	c.say("")
	if c.Yes {
		return nil
	}
	if c.Ask == nil {
		return fmt.Errorf("%w: to go on, add --yes", errStopped)
	}
	answer, err := c.Ask("Go on? Type yes", false)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(answer), "yes") {
		return errStopped
	}
	return nil
}

// apply does it.
func (c *Command) apply(ctx context.Context, work string, p *plan) error {
	const core, agent, edge = "innkeeper-core.service", "innkeeperd.service", "innkeeper-edge.service"
	// Until the database is replaced, all can go on as before.
	var oldKey func() error
	back := func(err error) error {
		if !p.fresh {
			if oldKey != nil {
				err = errors.Join(err, oldKey())
			}
			err = errors.Join(err, c.System.Systemctl(ctx, "start", core, agent))
		}
		return err
	}
	c.say("Stopping Innkeeper on this server …")
	if err := c.System.Systemctl(ctx, "stop", core, agent); err != nil {
		return back(err)
	}
	if p.fresh {
		if err := c.settings(work); err != nil {
			return back(err)
		}
	}
	var err error
	if oldKey, err = c.keyFile(filepath.Join(work, ownbackup.KeyFile)); err != nil {
		return back(err)
	}
	c.say("Putting its database back …")
	done, err := c.System.Database(ctx, p.order)
	if err != nil && !done.Replaced {
		return back(fmt.Errorf("the database was not changed: %w", err))
	}
	if err != nil {
		more := ""
		if done.Copy != "" {
			more = "; a copy of the database as it was is in " + done.Copy
		}
		return fmt.Errorf("the database could not be put back: %w. Innkeeper is stopped; run this again once that is mended%s", err, more)
	}
	port, err := c.agentPort(p.fresh)
	if err != nil {
		return err
	}
	if len(done.Identity.Key) > 0 {
		// This server's agent reaches the control plane without any DNS.
		done.Identity.Address = net.JoinHostPort("127.0.0.1", port)
		if err := c.System.TakeIdentity(ctx, done.Identity); err != nil {
			return fmt.Errorf("make this server a part of the installation: %w", err)
		}
	}
	c.say("Starting Innkeeper …")
	if err := c.System.Systemctl(ctx, "enable", "--now", core); err != nil {
		return err
	}
	if err := c.wait(ctx, port); err != nil {
		return err
	}
	if err := c.System.Systemctl(ctx, "enable", "--now", edge); err != nil {
		return err
	}
	if p.fresh { // it has other settings; otherwise it serves the sites all the while
		if err := c.System.Systemctl(ctx, "restart", edge); err != nil {
			return err
		}
	}
	if err := c.System.Systemctl(ctx, "enable", "--now", agent); err != nil {
		return err
	}
	c.report(p, done)
	return nil
}

// agentPort is the port that servers connect to, which the settings of the
// backup may name.
func (c *Command) agentPort(fresh bool) (string, error) {
	listen := c.AgentListen
	if fresh {
		env, err := readEnv(c.path(c.EnvFile))
		if err != nil {
			return "", err
		}
		listen = cmp.Or(env[envListen], nodes.DefaultAgentListen)
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("the address %q that servers connect to: %w", listen, err)
	}
	return port, nil
}

// startLimit is how long the control plane may take to start: it updates its
// database first, if that is of an older version.
const startLimit = 2 * time.Minute

func (c *Command) wait(ctx context.Context, port string) error {
	for end := time.Now().Add(startLimit); ; {
		if c.System.Answers(ctx, port) {
			return nil
		}
		if time.Now().After(end) {
			return errors.New("the control plane does not answer: its log says why (journalctl -u innkeeper-core)")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// report says what is done, and what is left for people.
func (c *Command) report(p *plan, done Done) {
	c.say("")
	c.say("Innkeeper is back, as it was on %s: %s", p.order.Rebuild.Own[0].At.Local().Format(showTime), c.about.PublicURL)
	if len(done.Addresses) > 0 && strings.HasSuffix(c.about.PublicURL, "."+site.PreviewZone) {
		c.say("That name led to the old server's address, so the panel needs a new one, and you a new passkey there.")
		c.say("The installer does both next. After \"innkeeper-core restore\", run the installer.")
	} else {
		c.say("Sign in there with your passkey, as before.")
	}
	if done.Copy != "" {
		c.say("A copy of the database that was here is in %s.", done.Copy)
	}
	for _, a := range done.Addresses {
		c.say("")
		c.say("This server's address is %s; it was %s. Change the DNS records of your domains", a[1], a[0])
		c.say("to it. Their certificates follow by themselves.")
	}
	if p.fresh && len(done.Servers) > 0 {
		c.say("")
		c.say("The other servers (%s) connect by themselves if they reach the panel's address as before.", strings.Join(done.Servers, ", "))
		c.say("If they do not, see https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/recovery.md")
	}
	if done.BillingHeld {
		c.say("")
		c.say("Bills no longer come by themselves, and the shop is closed: Innkeeper does not know the bills")
		c.say("since the backup, and would use their numbers again. The console says under Bills → Renewals,")
		c.say("what to look at before you turn it on.")
	}
	if at, err := c.panelExpires(); err == nil && time.Now().After(at) {
		c.say("")
		c.say("The panel's certificate expired on %s. Browsers refuse it until there is a new one.", at.Local().Format(showTime))
	}
}

// panelExpires is until when the panel's certificate is valid.
func (c *Command) panelExpires() (time.Time, error) {
	env, err := readEnv(c.path(c.EnvFile))
	if err != nil || env[envCert] == "" {
		return time.Time{}, errors.Join(err, errors.New("no certificate"))
	}
	pair, err := tls.LoadX509KeyPair(c.path(env[envCert]), c.path(env[envKey]))
	if err != nil {
		return time.Time{}, err
	}
	return pair.Leaf.NotAfter, nil
}
