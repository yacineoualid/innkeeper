// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

const (
	// shareEvery is how often the agent looks at the database servers.
	shareEvery = 250 * time.Millisecond
	// longQuestion is from when on a question counts for its project. Shorter
	// ones are never touched.
	longQuestion = 250 * time.Millisecond
	// countEvery is how often it counts connections.
	countEvery = time.Second
	// groupPrefix starts the names of the projects' groups in a server's.
	groupPrefix = "ik-"
)

// dbShare holds projects to their share of the database servers (ADR-0035,
// decision 13). MariaDB does everybody's work in one program with a thread for
// each connection, and PostgreSQL has a process for each. The kernel can hold
// single threads of a service in a control group of their own. So whatever works
// on a long question of a project is moved into the project's group, which may
// use as much of the processor as the project itself, and back afterwards.
//
// Reading how much processor time a service has used costs next to nothing. The
// server is only asked who does what while it works, or once a second to count.
type dbShare struct {
	// groups is where the kernel's control groups are.
	groups  string
	cores   int
	log     *slog.Logger
	now     func() time.Time
	objects func(kind string) []*agentv1.DesiredObject
	// out runs a program and returns what it printed.
	out func(ctx context.Context, name string, args ...string) (string, error)
	// put writes to a file of the kernel's.
	put     func(path, value string) error
	servers []*sharedServer

	mu sync.Mutex
	// full are the accounts whose connections to a server were all in use, since
	// somebody asked.
	full map[string]fullShare
}

// fullShare says for how long all connections of an account were in use, and how
// many more were refused or closed.
type fullShare struct {
	last    time.Duration
	refused uint64
}

// sharedServer is one database server.
type sharedServer struct {
	name   string
	engine Engine

	watcher database.Watcher
	// group is the service's control group, and since when it is known.
	group string
	asked time.Time
	// used is the processor time that the service had used at a time.
	used   uint64
	usedAt time.Time
	// held are the threads and processes in projects' groups, by whose they are.
	held map[int]string
	// tidy says that groups of an earlier run of the agent were looked for.
	tidy bool
	// counted is when connections were counted last, and refused how many the
	// server had refused then; -1 if that is not known.
	counted time.Time
	refused int64
	// problem is what went wrong last, and told when that was logged.
	problem string
	told    time.Time
}

// dbLimits are an account's.
type dbLimits struct {
	cpuPercent, connections uint32
}

func newDBShare(engines map[string]Engine) *dbShare {
	d := &dbShare{
		groups: "/sys/fs/cgroup", cores: runtime.NumCPU(), log: slog.Default(), now: time.Now, out: output,
		put: func(path, value string) error { return os.WriteFile(path, []byte(value), 0o600) },
	}
	for _, name := range slices.Sorted(maps.Keys(engines)) {
		d.servers = append(d.servers, &sharedServer{name: engineName(name), engine: engines[name], refused: -1})
	}
	return d
}

// run looks until ctx ends, and then lets go of everything.
func (d *dbShare) run(ctx context.Context) {
	t := time.NewTicker(shareEvery)
	defer t.Stop()
	defer func() {
		for _, s := range d.servers {
			d.release(s)
			s.close()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		limits := d.limits()
		for _, s := range d.servers {
			err := d.look(ctx, s, limits)
			if ctx.Err() != nil {
				return
			}
			d.tell(s, err)
		}
	}
}

// tell logs a problem, and the same one again after an hour: it would come back
// with each long question.
func (d *dbShare) tell(s *sharedServer, err error) {
	if err == nil || err.Error() == s.problem && d.now().Sub(s.told) < time.Hour {
		return
	}
	s.problem, s.told = err.Error(), d.now()
	d.log.Warn("cannot hold projects to their share of a database server", "server", s.name, "error", err)
}

// limits returns the accounts that have one on their databases.
func (d *dbShare) limits() map[string]dbLimits {
	out := map[string]dbLimits{}
	if d.objects == nil {
		return out
	}
	for _, o := range d.objects(account.Kind) {
		a := o.GetAccount()
		if a == nil || o.GetDeleted() {
			continue
		}
		l := dbLimits{cpuPercent: a.GetLimits().GetCpuPercent(), connections: a.GetLimits().GetDatabaseConnections()}
		if int(l.cpuPercent) >= d.cores*100 {
			l.cpuPercent = 0 // it may have all
		}
		if l != (dbLimits{}) {
			out[a.GetName()] = l
		}
	}
	return out
}

func (d *dbShare) look(ctx context.Context, s *sharedServer, limits map[string]dbLimits) error {
	if len(limits) == 0 || !s.engine.Installed() {
		d.release(s)
		return nil
	}
	now := d.now()
	used, err := d.usage(ctx, s, now)
	if err != nil {
		s.close()
		return err
	}
	if s.group == "" {
		return nil // it does not run
	}
	if !s.tidy {
		d.leftovers(s)
		s.tidy = true
	}
	// A tenth of a core: whoever has a long question uses more.
	busy := s.usedAt.IsZero() || used < s.used || used-s.used > uint64(now.Sub(s.usedAt).Microseconds())/10 //nolint:gosec // never negative
	s.used, s.usedAt = used, now
	count := now.Sub(s.counted) >= countEvery && slices.ContainsFunc(slices.Collect(maps.Values(limits)), func(l dbLimits) bool { return l.connections > 0 })
	if !busy && len(s.held) == 0 && !count {
		return nil
	}
	if s.watcher == nil {
		if s.watcher, err = s.engine.Watch(ctx); err != nil {
			s.watcher = nil
			return err
		}
	}
	conns, err := s.watcher.Look(ctx)
	if err != nil {
		s.close()
		return err
	}
	err = d.divide(s, conns, limits)
	if count {
		err = errors.Join(err, d.count(ctx, s, conns, limits, now))
	}
	return err
}

// count closes what accounts have more than they may, and notes whose connections
// are all in use.
func (d *dbShare) count(ctx context.Context, s *sharedServer, conns []database.Connection, limits map[string]dbLimits, now time.Time) error {
	// What it is now it was since the last look, but for a time without looks.
	since := min(now.Sub(s.counted), 2*countEvery)
	s.counted = now
	closed, err := endMore(ctx, s.watcher, conns, limits)
	if err != nil {
		return err
	}
	// The server only says how many it refused in all. They were of those who
	// have as many as they may.
	refused, known, err := s.watcher.Refused(ctx)
	if err != nil {
		s.close()
		return err
	}
	more := uint64(0)
	if known && s.refused >= 0 && refused > uint64(s.refused) {
		more = refused - uint64(s.refused)
	}
	s.refused = -1
	if known {
		s.refused = int64(min(refused, math.MaxInt64)) //nolint:gosec // capped
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for acct, list := range connectionsOf(conns, limits) {
		if len(list) < int(limits[acct].connections) {
			continue
		}
		if d.full == nil {
			d.full = map[string]fullShare{}
		}
		f := d.full[acct]
		f.last += since
		f.refused += more + uint64(closed[acct]) //nolint:gosec // never negative
		d.full[acct] = f
	}
	return nil
}

// takeFull returns the accounts whose connections were all in use since the last
// call.
func (d *dbShare) takeFull() map[string]fullShare {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.full
	d.full = nil
	return out
}

// connectionsOf returns the connections of the accounts that have a limit on
// them. Temporary users are the database tools' and the backups'.
func connectionsOf(conns []database.Connection, limits map[string]dbLimits) map[string][]database.Connection {
	open := map[string][]database.Connection{}
	for _, c := range conns {
		if acct := c.Account(); !c.Helper && limits[acct].connections > 0 && !strings.HasPrefix(c.User, database.TemporaryPrefix) {
			open[acct] = append(open[acct], c)
		}
	}
	return open
}

// usage finds the service's group, and reads how much processor time it has used
// since it was started, in microseconds.
func (d *dbShare) usage(ctx context.Context, s *sharedServer, now time.Time) (uint64, error) {
	for range 2 {
		if s.group == "" {
			if now.Sub(s.asked) < 5*time.Second {
				return 0, nil
			}
			s.asked = now
			group, err := d.out(ctx, "systemctl", "show", "--property=ControlGroup", "--value", s.engine.Unit())
			if err != nil {
				return 0, fmt.Errorf("find the control group of %s: %w", s.engine.Unit(), err)
			}
			if group = strings.TrimSpace(group); group == "" {
				return 0, nil
			}
			s.group, s.usedAt, s.held = filepath.Join(d.groups, group), time.Time{}, nil
		}
		b, err := os.ReadFile(filepath.Join(s.group, "cpu.stat"))
		if errors.Is(err, fs.ErrNotExist) {
			// It was stopped, or is another one by now.
			s.group, s.asked, s.refused = "", time.Time{}, -1
			s.close()
			continue
		}
		if err != nil {
			return 0, err
		}
		for line := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
				return strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			}
		}
		return 0, errors.New("the kernel does not say how much processor time a service uses")
	}
	return 0, nil
}

// divide has every thread that works on a long question in its project's group,
// and all others in the service's.
func (d *dbShare) divide(s *sharedServer, conns []database.Connection, limits map[string]dbLimits) error {
	want := map[int]string{}
	for _, c := range conns {
		if acct := c.Account(); c.Running >= longQuestion && limits[acct].cpuPercent > 0 {
			want[c.Task] = acct
		}
	}
	var problem error
	for _, acct := range slices.Sorted(maps.Keys(accountsOf(want))) {
		// systemd takes the division away whenever it reads its units again,
		// without a word. So this looks each time.
		if err := d.ensureGroup(s, acct, limits[acct].cpuPercent); err != nil {
			return err
		}
	}
	for task, acct := range want {
		if s.held[task] == acct {
			continue
		}
		if err := d.move(filepath.Join(s.group, groupPrefix+acct), task); err != nil {
			delete(want, task)
			problem = err
		}
	}
	for task := range s.held {
		if _, still := want[task]; !still {
			_ = d.move(s.group, task) // or it is gone
		}
	}
	s.held = want
	if len(want) == 0 {
		d.removeGroups(s)
	}
	return problem
}

func accountsOf(held map[int]string) map[string]bool {
	out := map[string]bool{}
	for _, acct := range held {
		out[acct] = true
	}
	return out
}

// move puts a thread into a group. One that has ended meanwhile is no problem.
func (d *dbShare) move(group string, task int) error {
	err := d.put(filepath.Join(group, "cgroup.threads"), strconv.Itoa(task))
	if err != nil && !isGone(err) {
		return fmt.Errorf("move a database's thread into its project's control group: %w", err)
	}
	return nil
}

// isGone says that a thread or a process has ended.
func isGone(err error) bool { return errors.Is(err, syscall.ESRCH) }

// ensureGroup makes a project's group in the service's, with its limit.
func (d *dbShare) ensureGroup(s *sharedServer, acct string, percent uint32) error {
	group := filepath.Join(s.group, groupPrefix+acct)
	if _, err := os.Stat(group); err != nil {
		if err := os.Mkdir(group, 0o755); err != nil { //nolint:gosec // as systemd makes them
			return fmt.Errorf("make a control group: %w", err)
		}
		if err := d.put(filepath.Join(group, "cgroup.type"), "threaded"); err != nil {
			return fmt.Errorf("make a control group for threads: %w", err)
		}
	}
	quota := fmt.Sprintf("%d 100000", percent*1000)
	limit := filepath.Join(group, "cpu.max")
	//nolint:gosec // a file of the kernel, under a path that the agent makes
	if b, err := os.ReadFile(limit); err == nil && strings.TrimSpace(string(b)) == quota {
		return nil
	}
	if err := d.put(filepath.Join(s.group, "cgroup.subtree_control"), "+cpu"); err != nil {
		return fmt.Errorf("divide the processor time of %s: %w", s.engine.Unit(), err)
	}
	if err := d.put(limit, quota); err != nil {
		return fmt.Errorf("limit a project's questions: %w", err)
	}
	return nil
}

// release lets all go on as they like.
func (d *dbShare) release(s *sharedServer) {
	if s.group == "" || len(s.held) == 0 {
		return
	}
	for task := range s.held {
		_ = d.move(s.group, task)
	}
	s.held = nil
	d.removeGroups(s)
}

// leftovers takes over what an agent that was killed left in projects' groups.
func (d *dbShare) leftovers(s *sharedServer) {
	groups, _ := filepath.Glob(filepath.Join(s.group, groupPrefix+"*"))
	for _, g := range groups {
		b, _ := os.ReadFile(filepath.Join(g, "cgroup.threads")) //nolint:gosec // as above
		for _, f := range strings.Fields(string(b)) {
			if task, err := strconv.Atoi(f); err == nil {
				if s.held == nil {
					s.held = map[int]string{}
				}
				s.held[task] = strings.TrimPrefix(filepath.Base(g), groupPrefix)
			}
		}
	}
}

func (d *dbShare) removeGroups(s *sharedServer) {
	groups, _ := filepath.Glob(filepath.Join(s.group, groupPrefix+"*"))
	for _, g := range groups {
		_ = os.Remove(g) // the kernel keeps one that is in use
	}
}

func (s *sharedServer) close() {
	if s.watcher != nil {
		s.watcher.Close()
		s.watcher = nil
	}
}

// endMore closes the newest connections of the accounts that have more than they
// may, over all their users. Each user has the same limit besides, which the
// server itself refuses more than; this is for accounts with several users. It
// returns how many it closed of each account.
func endMore(ctx context.Context, w database.Watcher, conns []database.Connection, limits map[string]dbLimits) (map[string]int, error) {
	var end []uint64
	closed := map[string]int{}
	for acct, list := range connectionsOf(conns, limits) {
		most := int(limits[acct].connections)
		if len(list) <= most {
			continue
		}
		slices.SortFunc(list, func(a, b database.Connection) int { return cmp.Compare(a.ID, b.ID) })
		for _, c := range list[most:] {
			end = append(end, c.ID)
		}
		closed[acct] = len(list) - most
	}
	if len(end) == 0 {
		return nil, nil
	}
	slices.Sort(end)
	return closed, w.End(ctx, end)
}
