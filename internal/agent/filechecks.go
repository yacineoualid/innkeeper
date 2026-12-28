// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/filecheck"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/scan"
)

const (
	// A project's files are looked through between nightFrom and nightTo, by the server's
	// clock, and no more than once in lookEvery. One that had none for lookLate, as its
	// server is off at night, gets it at any time.
	nightFrom, nightTo = 1, 6
	lookEvery          = 20 * time.Hour
	// lookClosely is how often those of new customers are, at any time of the day (ADR-0052).
	lookClosely = time.Hour
	lookLate    = 48 * time.Hour
	// lookPoll is how often the agent looks whether it is time for one.
	lookPoll = 5 * time.Minute
	// allViruses is how often ClamAV looks at all files: its signatures are new ones then.
	allViruses = 30 * 24 * time.Hour
	// maxCheckItems is how many plugins and themes a report has.
	maxCheckItems = 500
	// maxFindings is how many bytes the findings take in a report, of which the control
	// plane keeps 256 KiB.
	maxFindings = 150 << 10
	// checkClient names the file sessions of this.
	checkClient = "checks"
)

// fileChecks looks for harmful files in the projects, one after the other, and sets aside
// what somebody wants gone (ADR-0041).
type fileChecks struct {
	host *filecheck.Host
	// files work in a project's home as the project.
	files *files
	// objects are the node's, and requeue has an account reported again.
	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)
	// works says whether this server can look at all.
	works func() bool
	now   func() time.Time
	log   *slog.Logger
	wake  chan struct{}
	// loose are files that are in no project.
	loose *looseFiles

	// acting has one change of a project's files at a time.
	acting sync.Mutex

	mu sync.Mutex
	// clamav looks for viruses as well; nil if nobody wants that.
	clamav *filecheck.ClamAV
	states map[string]*fileCheck
	// asked are the accounts that somebody wants looked at now.
	asked []string
}

// fileCheck is how it is with an account's files, as the agent keeps it on disk.
type fileCheck struct {
	// StartedAt is when the last look began, whatever came of it.
	StartedAt time.Time `json:"started_at"`
	// VirusesAt is when ClamAV last looked at all files; zero if it missed some since.
	VirusesAt time.Time `json:"viruses_at"`
	// Problem is why it ended without an answer.
	Problem string `json:"problem,omitempty"`
	// Report is what the last whole one found.
	Report *scan.Report    `json:"report,omitempty"`
	Items  []publishedItem `json:"items,omitempty"`
	going  bool
}

type publishedItem struct {
	Root   string           `json:"root"`
	Item   scan.Item        `json:"item"`
	Newest filecheck.Newest `json:"newest"`
}

func newFileChecks(f *files, units unitManager) *fileChecks {
	c := &fileChecks{
		host: &filecheck.Host{
			Root: "/",
			Start: func(ctx context.Context, acct string) error {
				return units.Systemctl(ctx, "start", checkUnit(acct))
			},
			StartClamAV: func(ctx context.Context, acct string) error {
				return units.Systemctl(ctx, "start", "innkeeper-virus@"+acct+".service")
			},
			Owner: func() (uid, gid int, err error) {
				u, err := user.Lookup(filecheck.User)
				if err != nil {
					return 0, 0, fmt.Errorf("the %s user is missing: install the innkeeper-agent package again", filecheck.User)
				}
				uid, err1 := strconv.Atoi(u.Uid)
				gid, err2 := strconv.Atoi(u.Gid)
				return uid, gid, errors.Join(err1, err2)
			},
			Chown: os.Chown, HTTP: http.DefaultClient, Now: time.Now,
		},
		files: f, works: func() bool { return os.Geteuid() == 0 && units.Running() }, now: time.Now, log: slog.Default(), wake: make(chan struct{}, 1),
	}
	c.loose = &looseFiles{checks: c, log: c.log, start: func(ctx context.Context) error {
		return units.Systemctl(ctx, "start", looseService)
	}}
	return c
}

func checkUnit(acct string) string { return "innkeeper-scan@" + acct + ".service" }

func (c *fileChecks) stateFile(acct string) string {
	return filepath.Join(c.host.Root, filecheck.Dir, acct, "state.json")
}

// state returns an account's state, from the disk after a restart. Call it with mu held.
func (c *fileChecks) state(acct string) *fileCheck {
	if s, ok := c.states[acct]; ok {
		return s
	}
	s := &fileCheck{}
	if b, err := os.ReadFile(c.stateFile(acct)); err == nil {
		if json.Unmarshal(b, s) != nil {
			s = &fileCheck{}
		}
	}
	if c.states == nil {
		c.states = map[string]*fileCheck{}
	}
	c.states[acct] = s
	return s
}

// save writes an account's state down. Call it with mu held.
func (c *fileChecks) save(acct string) {
	b, err := json.Marshal(c.state(acct))
	if err == nil {
		err = os.MkdirAll(filepath.Dir(c.stateFile(acct)), 0o711) //nolint:gosec // the service goes through it to its own folder
	}
	if err == nil {
		err = os.WriteFile(c.stateFile(acct)+".new", b, 0o600)
	}
	if err == nil {
		err = os.Rename(c.stateFile(acct)+".new", c.stateFile(acct))
	}
	if err != nil {
		c.log.Warn("cannot keep what was found in a project's files", "project", acct, "error", err)
	}
}

// accounts are those that can be looked at: on this node, and not waiting for their data.
func (c *fileChecks) accounts() map[string]*agentv1.DesiredObject {
	out := map[string]*agentv1.DesiredObject{}
	if c.objects == nil {
		return out
	}
	for _, o := range c.objects(account.Kind) {
		if spec, bad := accountOf(o); bad == nil && !o.GetDeleted() && !spec.GetHeld() {
			out[spec.GetName()] = o
		}
	}
	return out
}

func (c *fileChecks) background(ctx context.Context) {
	if !c.works() {
		return
	}
	for {
		acct, id := c.next()
		if acct != "" {
			c.look(ctx, acct, id)
			if ctx.Err() == nil {
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-time.After(lookPoll):
		}
	}
}

// next is the account to look at now, if any: one that somebody asked for, or the one that
// waited longest.
func (c *fileChecks) next() (acct, id string) {
	all := c.accounts()
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.asked) > 0 {
		acct, c.asked = c.asked[0], c.asked[1:]
		if o := all[acct]; o != nil {
			return acct, o.GetId()
		}
	}
	now := c.now()
	night := now.Local().Hour() >= nightFrom && now.Local().Hour() < nightTo
	var oldest time.Time
	acct = ""
	for name, o := range all {
		at := c.state(name).StartedAt
		waited := now.Sub(at)
		if at.After(now) { // the clock was set back
			waited = lookLate
		}
		if o.GetAccount().GetClosely() {
			if waited < lookClosely {
				continue
			}
		} else if waited < lookEvery || !night && (at.IsZero() || waited < lookLate) {
			continue
		}
		if acct == "" || at.Before(oldest) || at.Equal(oldest) && name < acct {
			acct, id, oldest = name, o.GetId(), at
		}
	}
	return acct, id
}

// look looks at one account.
func (c *fileChecks) look(ctx context.Context, acct, id string) {
	c.set(acct, id, func(s *fileCheck) { s.going, s.StartedAt = true, c.now() })
	viruses := c.viruses(ctx, acct)
	report, problems, err := c.host.Look(ctx, acct, viruses)
	if ctx.Err() != nil {
		c.set(acct, id, func(s *fileCheck) { s.going = false })
		return
	}
	for _, p := range problems {
		c.log.Warn("a project's files cannot all be compared", "project", acct, "error", p)
	}
	if err != nil {
		c.log.Warn("cannot look for harmful files", "project", acct, "error", err)
		c.set(acct, id, func(s *fileCheck) {
			s.going, s.Problem = false, "The server could not look through the files. Its journal says why."
		})
		return
	}
	items := c.items(ctx, report.WordPress)
	c.set(acct, id, func(s *fileCheck) {
		s.going, s.Problem, s.Report, s.Items = false, "", report, items
		switch {
		case viruses == filecheck.NoViruses || filecheck.Missed(problems):
			s.VirusesAt = time.Time{}
		case viruses == filecheck.AllFiles:
			s.VirusesAt = s.StartedAt
		}
	})
	if err := errors.Join(c.host.Tidy(), c.host.TidyAside(acct)); err != nil {
		c.log.Warn("cannot delete old files of the file checks", "project", acct, "error", err)
	}
}

// useClamAV has the looks from now on look for viruses, or not.
func (c *fileChecks) useClamAV(a *filecheck.ClamAV) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clamav = a
}

// viruses says what ClamAV is to look at in this look, and gets it new signatures.
func (c *fileChecks) viruses(ctx context.Context, acct string) filecheck.Viruses {
	c.mu.Lock()
	a, at := c.clamav, c.state(acct).VirusesAt
	c.mu.Unlock()
	if a == nil {
		return filecheck.NoViruses
	}
	if err := a.Refresh(ctx); err != nil {
		c.log.Warn("ClamAV goes on with the signatures that it has", "error", err)
		if a.Signatures().IsZero() {
			return filecheck.NoViruses
		}
	}
	if c.now().Sub(at).Abs() >= allViruses {
		return filecheck.AllFiles
	}
	return filecheck.NewFiles
}

// items are the WordPresses, plugins and themes of an account, with what their makers have
// now. Those that do not answer are asked the next night.
func (c *fileChecks) items(ctx context.Context, all []scan.WordPress) []publishedItem {
	var out []publishedItem
	silent := 0
	for _, w := range all {
		for _, i := range append(append([]scan.Item{w.Core}, w.Plugins...), w.Themes...) {
			if len(out) == maxCheckItems {
				return out
			}
			one := publishedItem{Root: w.Root, Item: i}
			if i.Valid() && silent < 3 {
				n, err := c.host.Newest(ctx, i)
				if err != nil {
					silent++
					c.log.Warn("WordPress.org does not say what is newest", "of", i.Label(), "error", err)
				}
				one.Newest = n
			}
			out = append(out, one)
		}
	}
	return out
}

// set changes an account's state, keeps it, and has it reported, unless the account went
// meanwhile.
func (c *fileChecks) set(acct, id string, change func(s *fileCheck)) {
	if c.accounts()[acct] == nil {
		return
	}
	c.mu.Lock()
	change(c.state(acct))
	c.save(acct)
	c.mu.Unlock()
	if c.requeue != nil {
		c.requeue(account.Kind, id)
	}
}

var findingKinds = map[scan.Kind]agentv1.FileFindingKind{
	scan.Changed: agentv1.FileFindingKind_FILE_FINDING_KIND_CHANGED, scan.Added: agentv1.FileFindingKind_FILE_FINDING_KIND_ADDED,
	scan.OutOfPlace: agentv1.FileFindingKind_FILE_FINDING_KIND_OUT_OF_PLACE, scan.Harmful: agentv1.FileFindingKind_FILE_FINDING_KIND_HARMFUL,
	scan.Virus: agentv1.FileFindingKind_FILE_FINDING_KIND_VIRUS,
}

var fileSigns = map[scan.Sign]agentv1.FileSign{
	scan.RunsRequest: agentv1.FileSign_FILE_SIGN_RUNS_REQUEST, scan.RunsHidden: agentv1.FileSign_FILE_SIGN_RUNS_HIDDEN,
	scan.HidesNames: agentv1.FileSign_FILE_SIGN_HIDES_NAMES, scan.KnownShell: agentv1.FileSign_FILE_SIGN_KNOWN_SHELL,
	scan.CodeInPicture: agentv1.FileSign_FILE_SIGN_CODE_IN_PICTURE, scan.RunsPictures: agentv1.FileSign_FILE_SIGN_RUNS_PICTURES, scan.FalsePage: agentv1.FileSign_FILE_SIGN_FALSE_PAGE,
}

var publishedKinds = map[scan.ItemKind]agentv1.PublishedKind{
	scan.Core: agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS, scan.Plugin: agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN, scan.Theme: agentv1.PublishedKind_PUBLISHED_KIND_THEME,
}

var sums = regexp.MustCompile(`^[0-9a-f]{64}$`)

// report is what the control plane hears of an account; nil before the first look. What the
// service says is checked once more, as hostile files went through it.
func (c *fileChecks) report(acct string) *agentv1.FileCheckReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.state(acct)
	if s.StartedAt.IsZero() {
		return nil
	}
	out := &agentv1.FileCheckReport{Running: s.going, Problem: s.Problem}
	for _, i := range s.Items {
		out.Items = append(out.Items, &agentv1.PublishedItem{
			Kind: publishedKinds[i.Item.Kind], Root: shorten(i.Root, 1024), Slug: shorten(i.Item.Slug, 100), Title: shorten(i.Item.Title, 100), Version: shorten(i.Item.Version, 40),
			Newest: i.Newest.Version, Gone: i.Newest.Gone, Unsafe: i.Newest.Unsafe, Compared: i.Item.Compared,
		})
	}
	r := s.Report
	if r == nil {
		return out
	}
	out.LookedAt, out.Files, out.Partial = timestamppb.New(r.FinishedAt), uint64(max(r.Files, 0)), r.Partial //nolint:gosec // not negative
	out.More = uint64(max(r.More, 0))                                                                        //nolint:gosec // not negative
	size := 0
	for _, f := range r.Findings[:min(len(r.Findings), scan.MaxFindings)] {
		if findingKinds[f.Kind] == 0 || !sums.MatchString(f.SHA256) || f.Path == "" || len(f.Path) > 1024 {
			continue
		}
		m := &agentv1.FileFinding{
			Path: f.Path, Kind: findingKinds[f.Kind], Of: shorten(f.Of, 150), Virus: shorten(f.Name, 100), Sha256: f.SHA256,
			SizeBytes: uint64(max(f.Size, 0)), ChangedAt: timestamppb.New(f.ChangedAt), Original: f.Original, //nolint:gosec // not negative
		}
		for _, sign := range f.Signs {
			if v := fileSigns[sign]; v != 0 {
				m.Signs = append(m.Signs, v)
			}
		}
		if size += proto.Size(m) + 4; size > maxFindings {
			out.More++
			continue
		}
		out.Findings = append(out.Findings, m)
	}
	return out
}

// forget deletes all that is kept about an account that is gone.
func (c *fileChecks) forget(acct string) error {
	c.mu.Lock()
	delete(c.states, acct)
	c.mu.Unlock()
	return c.host.Forget(acct)
}

// answer looks when somebody asks, and sets files aside or puts them back.
func (c *fileChecks) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	var acct string
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_StartFileCheck:
		acct = b.StartFileCheck.GetAccount()
	case *agentv1.AgentRequest_SetFileAside:
		acct = b.SetFileAside.GetAccount()
	case *agentv1.AgentRequest_PutOriginalBack:
		acct = b.PutOriginalBack.GetAccount()
	case *agentv1.AgentRequest_ListFilesAside:
		acct = b.ListFilesAside.GetAccount()
	case *agentv1.AgentRequest_PutFileBack:
		acct = b.PutFileBack.GetAccount()
	default:
		return nil, false
	}
	o := c.accounts()[acct]
	if o == nil {
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "the project is not on this server"), true
	}
	if !c.works() {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "this server cannot look through files: the agent does not run as root under systemd"), true
	}
	resp := &agentv1.AgentResponse{}
	var err error
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_StartFileCheck:
		c.start(acct)
		resp.Result = &agentv1.AgentResponse_StartFileCheck{StartFileCheck: &agentv1.StartFileCheckResponse{}}
	case *agentv1.AgentRequest_SetFileAside:
		var a filecheck.Aside
		a, err = c.setAside(ctx, o, b.SetFileAside.GetPath(), b.SetFileAside.GetSha256(), false)
		resp.Result = &agentv1.AgentResponse_SetFileAside{SetFileAside: &agentv1.SetFileAsideResponse{File: asideMessage(a)}}
	case *agentv1.AgentRequest_PutOriginalBack:
		var a filecheck.Aside
		a, err = c.setAside(ctx, o, b.PutOriginalBack.GetPath(), b.PutOriginalBack.GetSha256(), true)
		resp.Result = &agentv1.AgentResponse_PutOriginalBack{PutOriginalBack: &agentv1.PutOriginalBackResponse{File: asideMessage(a)}}
	case *agentv1.AgentRequest_ListFilesAside:
		var all []filecheck.Aside
		all, err = c.host.Asides(acct)
		out := &agentv1.ListFilesAsideResponse{}
		for _, a := range all {
			out.Files = append(out.Files, asideMessage(a))
		}
		resp.Result = &agentv1.AgentResponse_ListFilesAside{ListFilesAside: out}
	case *agentv1.AgentRequest_PutFileBack:
		var p string
		p, err = c.putBack(o, b.PutFileBack.GetId())
		resp.Result = &agentv1.AgentResponse_PutFileBack{PutFileBack: &agentv1.PutFileBackResponse{Path: p}}
	}
	if err != nil {
		return fileError(req, err), true
	}
	return resp, true
}

func asideMessage(a filecheck.Aside) *agentv1.FileAside {
	return &agentv1.FileAside{
		Id: a.ID, Path: a.Path, Sha256: a.SHA256, SizeBytes: uint64(max(a.Size, 0)), //nolint:gosec // not negative
		At: timestamppb.New(a.At), DeletedAt: timestamppb.New(a.At.Add(filecheck.AsideFor)),
	}
}

func (c *fileChecks) start(acct string) {
	c.mu.Lock()
	if !slices.Contains(c.asked, acct) && !c.state(acct).going {
		c.asked = append(c.asked, acct)
	}
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// setAside takes a file that was found out of a home, and keeps it. With original, its
// makers' takes its place.
func (c *fileChecks) setAside(ctx context.Context, o *agentv1.DesiredObject, name, sum string, original bool) (filecheck.Aside, error) {
	acct, uid := o.GetAccount().GetName(), o.GetAccount().GetUid()
	c.mu.Lock()
	s := c.state(acct)
	i := -1
	var all []scan.WordPress
	if s.Report != nil {
		all = s.Report.WordPress
		i = slices.IndexFunc(s.Report.Findings, func(f scan.Finding) bool { return f.Path == name && f.SHA256 == sum })
	}
	var found scan.Finding
	if i >= 0 {
		found = s.Report.Findings[i]
	}
	c.mu.Unlock()
	home := c.files.home(acct)
	p, err := within(home, path.Join(home, name))
	if i < 0 || err != nil || p != home+"/"+name {
		return filecheck.Aside{}, userError{"this file is not on the list any more"}
	}
	var theirs []byte
	if original {
		if !found.Original {
			return filecheck.Aside{}, userError{"nobody published this file"}
		}
		var item scan.Item
		if item, theirs, err = c.host.Original(ctx, all, name); err != nil {
			return filecheck.Aside{}, userError{"the original of " + item.Label() + " cannot be had: " + oneLine(err)}
		}
	}
	c.acting.Lock()
	defer c.acting.Unlock()
	session, release, err := c.files.session(acct, uid, checkClient)
	if err != nil {
		return filecheck.Aside{}, err
	}
	defer release()
	a, err := c.take(session.client, acct, name, p, sum, theirs)
	if err != nil {
		if lostSession(err) {
			c.files.drop(session)
		}
		return filecheck.Aside{}, err
	}
	c.set(acct, o.GetId(), func(s *fileCheck) {
		if s.Report != nil {
			s.Report.Findings = slices.DeleteFunc(s.Report.Findings, func(f scan.Finding) bool { return f.Path == name })
		}
	})
	return a, nil
}

// take keeps a file and removes it, or puts theirs in its place.
func (c *fileChecks) take(s *sftp.Client, acct, name, p, sum string, theirs []byte) (filecheck.Aside, error) {
	fi, err := s.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return filecheck.Aside{}, userError{"this file is gone already"}
	}
	if err != nil {
		return filecheck.Aside{}, err
	}
	if !fi.Mode().IsRegular() {
		return filecheck.Aside{}, userError{"this is not a file any more"}
	}
	if fi.Size() > filecheck.MaxAsideSize {
		return filecheck.Aside{}, userError{"this file is larger than 256 MiB: delete it in the file manager"}
	}
	f, err := s.Open(p)
	if errors.Is(err, fs.ErrPermission) {
		// Who breaks in takes the rights away, so that nobody deletes the file.
		if err = s.Chmod(p, 0o600); err == nil {
			f, err = s.Open(p)
		}
	}
	if err != nil {
		return filecheck.Aside{}, err
	}
	a, err := c.host.Keep(acct, filecheck.Aside{Path: name, SHA256: sum, Size: fi.Size(), Mode: fi.Mode().Perm()}, func(w io.Writer) error {
		h := sha256.New()
		if _, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(f, filecheck.MaxAsideSize)); err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != sum {
			return userError{"this file changed since it was found: look again"}
		}
		return nil
	})
	_ = f.Close()
	if errors.Is(err, filecheck.ErrFull) {
		return filecheck.Aside{}, userError{err.Error()}
	}
	if err != nil {
		return filecheck.Aside{}, err
	}
	err = c.inFolder(s, path.Dir(p), func() error {
		if theirs == nil {
			return s.Remove(p)
		}
		return replaceFile(s, p, theirs, fi.Mode().Perm()|0o600)
	})
	if err != nil {
		return filecheck.Aside{}, errors.Join(err, c.host.Drop(acct, a.ID))
	}
	return a, nil
}

// inFolder does something in a folder, though its owner took away the right to write in it.
func (c *fileChecks) inFolder(s *sftp.Client, dir string, do func() error) error {
	err := do()
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	fi, statErr := s.Stat(dir)
	if statErr != nil || fi.Mode().Perm()&0o300 == 0o300 {
		return err
	}
	if chmodErr := s.Chmod(dir, fi.Mode().Perm()|0o700); chmodErr != nil {
		return err
	}
	return errors.Join(do(), s.Chmod(dir, fi.Mode().Perm()))
}

func replaceFile(s *sftp.Client, p string, content []byte, mode fs.FileMode) error {
	tmp := path.Join(path.Dir(p), ".innkeeper-"+randomHex(8)+".tmp")
	f, err := s.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if err = errors.Join(err, f.Close()); err == nil {
		err = s.Chmod(tmp, mode)
	}
	if err == nil {
		err = s.PosixRename(tmp, p)
	}
	if err != nil {
		_ = s.Remove(tmp)
	}
	return err
}

// putBack puts a file that was set aside where it was.
func (c *fileChecks) putBack(o *agentv1.DesiredObject, id string) (string, error) {
	acct, uid := o.GetAccount().GetName(), o.GetAccount().GetUid()
	c.acting.Lock()
	defer c.acting.Unlock()
	a, kept, err := c.host.Kept(acct, id)
	if errors.Is(err, fs.ErrNotExist) {
		return "", userError{"this file is not kept any more"}
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = kept.Close() }()
	home := c.files.home(acct)
	p, err := within(home, path.Join(home, a.Path))
	if err != nil {
		return "", err
	}
	session, release, err := c.files.session(acct, uid, checkClient)
	if err != nil {
		return "", err
	}
	defer release()
	s := session.client
	err = func() error {
		if there, err := exists(s, p); err != nil || there {
			return cmp.Or(err, error(userError{"there is a file at " + a.Path + " already"}))
		}
		if err := s.MkdirAll(path.Dir(p)); err != nil {
			return err
		}
		return c.inFolder(s, path.Dir(p), func() error {
			f, err := s.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
			if err != nil {
				return err
			}
			_, err = kept.Seek(0, io.SeekStart)
			if err == nil {
				_, err = f.ReadFrom(kept)
			}
			if err = errors.Join(err, f.Close()); err == nil {
				err = s.Chmod(p, a.Mode.Perm())
			}
			if err != nil {
				_ = s.Remove(p)
			}
			return err
		})
	}()
	if err != nil {
		if lostSession(err) {
			c.files.drop(session)
		}
		return "", err
	}
	return a.Path, c.host.Drop(acct, id)
}
