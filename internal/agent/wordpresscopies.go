// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"cmp"
	"context"
	_ "embed" // for the script
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/sendmail"
	"github.com/yacineoualid/innkeeper/internal/support/mailbox"
)

// Copies of WordPress sites (ADR-0087). A copy is filled as an app is installed
// (installations.go). The folder sendmail.CopyFolder beside its document root
// marks it: the plugin in it and the sendmail of the projects hold its mail
// back while that is there.

//go:embed wordpress-copy.sh
var wordPressCopy string

// wordPressCopier copies a site's WordPress into the folder of another one.
var wordPressCopier = wordPressCommon + wordPressCopy

//go:embed wordpress-compare.sh
var wordPressCompare string

// wordPressComparer says what was changed in a copy.
var wordPressComparer = wordPressCommon + wordPressCompare

const (
	// copyLimit is how long the copying may take: a shop with years of pictures
	// has a lot of them.
	copyLimit = 3 * time.Hour
	// maxChanges is how many changes of a copy are told, and brought at once.
	maxChanges = 500
	// copyLeft is the file with how many KiB more the project may use, for the
	// script; empty if it has no limit.
	copyLeft = "left"
	// maxHeldMails is how many mails of a copy are read, and maxHeldMail how
	// much of one. The copy keeps fewer and less.
	maxHeldMails = 500
	maxHeldMail  = 1 << 20
)

// copyAbout is what the plugin in a copy reads from its mark.
type copyAbout struct {
	Of      string `json:"of"`
	Address string `json:"address"`
	// Made is 0 while the copy is being made.
	Made int64 `json:"made"`
}

// ensureCopyMark makes the folder that says that a site is a copy, and keeps
// what is in it right. For any other site it does nothing.
func (s *sites) ensureCopyMark(spec *agentv1.SiteSpec) error {
	c := spec.GetCopy()
	if c == nil {
		return nil
	}
	about := copyAbout{Of: c.GetOfSite(), Address: c.GetAddress()}
	if c.GetMadeAt() != nil {
		about.Made = c.GetMadeAt().GetSeconds()
	}
	body, err := json.Marshal(about)
	if err != nil {
		return err
	}
	return s.mark(spec, sendmail.CopyAbout, string(body))
}

// mark has a file in the folder that marks a copy say what it should.
func (s *sites) mark(spec *agentv1.SiteSpec, name, body string) error {
	dir, err := unix.Open(filepath.Join(s.root, account.Home(spec.GetAccount())), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("open the home: %w", err)
	}
	defer func() { _ = unix.Close(dir) }()
	folders := folderOf(spec)
	for _, name := range folders[:len(folders)-1] {
		next, err := unix.Openat(dir, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		if err != nil {
			return fmt.Errorf("open %s (it must be a directory, not a link): %w", name, err)
		}
		_ = unix.Close(dir)
		dir = next
	}
	uid := int(spec.GetUid())
	mark, err := s.ensureDir(dir, sendmail.CopyFolder, 0o700, uid, uid)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(mark) }()
	if there, err := isFile(mark, name, body); err != nil || there {
		return err
	}
	return s.writeFile(mark, name, body, uid)
}

// removeCopyFiles removes the folder of a copy that is being removed, with all
// that is in it. The account can put links there at any moment: os.Root follows
// none that lead out of the home.
func (s *sites) removeCopyFiles(spec *agentv1.SiteSpec) error {
	if spec.GetCopy() == nil || spec.GetDocumentRoot() != site.DocumentRoot(spec.GetAccount(), spec.GetName(), "") {
		return nil
	}
	home, err := os.OpenRoot(filepath.Join(s.root, account.Home(spec.GetAccount())))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the account went first
	}
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	if err := home.RemoveAll(path.Join("sites", spec.GetName())); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// checkCopy says what is wrong with an installation that is a copy, or "".
func checkCopy(spec *agentv1.AppInstallationSpec) string {
	switch of := spec.GetWordpressCopy().GetOfSite(); {
	case site.CheckName(of) != nil:
		return fmt.Sprintf("site name %q is not valid", of)
	case of == spec.GetSite():
		return "a site cannot be a copy of itself"
	}
	return ""
}

// mayCopy says why a copy cannot be begun now, or returns nil.
func (i *installations) mayCopy(spec *agentv1.AppInstallationSpec) *Result {
	no := func(reason, message string) *Result {
		r := failed(reason, message)
		return &r
	}
	of := i.wordpress.find(spec.GetAccount(), spec.GetWordpressCopy().GetOfSite())
	if of == nil {
		return no("NoSite", "the site "+spec.GetWordpressCopy().GetOfSite()+" is gone, or is no PHP site any longer")
	}
	if there, err := i.wordpress.present(of); err != nil {
		return no("SystemError", oneLine(err))
	} else if !there {
		return no("NoWordPress", "the site "+of.GetName()+" has no WordPress in its folder")
	}
	if i.wordpress.busy(siteKey(of)) {
		return no("SiteBusy", "the WordPress of "+of.GetName()+" is being changed; the agent tries again in a minute")
	}
	return nil
}

// markCopy says in the copy's folder that it is one, before the first program
// of it runs: it would send mail otherwise. And it notes how much room there is.
func (i *installations) markCopy(spec *agentv1.AppInstallationSpec) *Result {
	no := func(reason, message string) *Result {
		r := failed(reason, message)
		return &r
	}
	here := i.wordpress.find(spec.GetAccount(), spec.GetSite())
	if here.GetCopy() == nil {
		return no("NoSite", "the copy's own site is not on this server yet; the agent tries again in a minute")
	}
	if err := i.sites.ensureCopyMark(here); err != nil {
		return no("DocumentRoot", "mark the site as a copy: "+err.Error())
	}
	// Not in what the service gets: a new number there would begin a failed one again.
	left := ""
	if i.left != nil {
		if n, ok := i.left(spec.GetUid()); ok {
			left = strconv.FormatUint(n>>10, 10)
		}
	}
	if err := i.sites.mark(here, copyLeft, left); err != nil {
		return no("DocumentRoot", "note how much room the project has: "+err.Error())
	}
	return nil
}

// copying reports whether a copy of a site is being made. Its WordPress is not
// changed meanwhile: half of the copy would be from before.
func (i *installations) copying(ctx context.Context, acct, name string) bool {
	if i.objects == nil {
		return false
	}
	return slices.ContainsFunc(i.objects(installation.Kind), func(o *agentv1.DesiredObject) bool {
		spec, bad := installationOf(o)
		if bad != nil || o.GetDeleted() || spec.GetAccount() != acct || spec.GetWordpressCopy().GetOfSite() != name {
			return false
		}
		state, err := i.procs.units.State(ctx, installUnit(spec))
		return err == nil && goesOn(state)
	})
}

// copyService is what makes a copy, beside the copy's document root.
func (i *installations) copyService(generation int64, spec *agentv1.AppInstallationSpec) cage.Service {
	folder := path.Join(siteFolder(spec), installFolder)
	from := site.DocumentRoot(spec.GetAccount(), spec.GetWordpressCopy().GetOfSite(), "")
	if of := i.wordpress.find(spec.GetAccount(), spec.GetWordpressCopy().GetOfSite()); of != nil {
		from = of.GetDocumentRoot()
	}
	env := map[string]string{
		"PATH":                   runtimes.Bin(installRuntime(spec)) + ":" + cage.DefaultPath,
		"INNKEEPER_INSTALLATION": strconv.FormatInt(generation, 10),
		"WP_CLI":                 runtimes.WPCLI,
		"WP_ROOT":                folder,
		"WP_TO":                  site.DocumentRoot(spec.GetAccount(), spec.GetSite(), ""),
		"WP_FROM":                from,
		"WP_SITE":                spec.GetSite(),
		"WP_URL":                 spec.GetUrl(),
		"DB_NAME":                spec.GetDatabase(),
		"DB_USER":                spec.GetDatabaseUser(),
		"DB_PASSWORD":            spec.GetDatabasePassword().GetValue(),
	}
	return cage.Service{Command: wordPressCopier, Folder: folder, Env: env}
}

// changeID is what the names of changes in a copy look like.
var changeID = regexp.MustCompile(`^(core|look|terms|pictures|translations|settings|post:[0-9]{1,20}|(plugin|theme|files|table):[^\x00-\x1f]{1,200})$`)

// liveOf returns the site that a copy was made of, or says why it cannot.
func (w *wordPress) liveOf(here *agentv1.SiteSpec) (*agentv1.SiteSpec, string) {
	if here.GetCopy() == nil {
		return nil, "the site is no copy"
	}
	if here.GetCopy().GetMadeAt() == nil {
		return nil, "the copy is not there yet"
	}
	live := w.find(here.GetAccount(), here.GetCopy().GetOfSite())
	if live == nil {
		return nil, "the site that it is a copy of is gone"
	}
	if there, err := w.present(live); err != nil || !there {
		return nil, "the site that it is a copy of has no WordPress in its folder any longer"
	}
	return live, ""
}

// checkBring says what the script gets to bring something from a copy to a site,
// or why that cannot be.
func (w *wordPress) checkBring(live *agentv1.SiteSpec, b *agentv1.WordPressBring) (env map[string]string, bad string) {
	here := w.find(live.GetAccount(), b.GetCopy())
	if here == nil {
		return nil, "the project has no such copy on this server"
	}
	of, why := w.liveOf(here)
	switch {
	case why != "":
		return nil, why
	case of.GetName() != live.GetName():
		return nil, "it is a copy of another site"
	case len(b.GetChanges()) == 0:
		return nil, "nothing to bring was chosen"
	case len(b.GetChanges()) > maxChanges || len(b.GetOver()) > maxChanges:
		return nil, "too much at once was chosen"
	case w.busy(siteKey(here)):
		return nil, "the copy's WordPress is being changed: wait until that is done"
	}
	for _, id := range slices.Concat(b.GetChanges(), b.GetOver()) {
		if !changeID.MatchString(id) {
			return nil, "a change has a name that cannot be used"
		}
	}
	return map[string]string{
		"WP_COPY": here.GetDocumentRoot(), "WP_UNITS": strings.Join(b.GetChanges(), "\n"), "WP_OVER": strings.Join(b.GetOver(), "\n"),
	}, ""
}

// changeSays is a change as copy-changes.php tells it.
type changeSays struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	State       string   `json:"state"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	Count       uint32   `json:"count"`
	LiveChanged bool     `json:"live_changed"`
	Active      string   `json:"active"`
	Names       []string `json:"names"`
}

// compareSays is what the comparing prints.
type compareSays struct {
	Units   []changeSays `json:"units"`
	More    uint32       `json:"more"`
	Skipped []string     `json:"skipped"`
	Since   struct {
		Orders   uint32 `json:"orders"`
		Comments uint32 `json:"comments"`
		People   uint32 `json:"people"`
		Posts    uint32 `json:"posts"`
	} `json:"since"`
	Error string `json:"error"`
}

func (s compareSays) message() *agentv1.CompareWordPressCopyResponse {
	if s.Error != "" {
		return &agentv1.CompareWordPressCopyResponse{Error: clean(s.Error, 500)}
	}
	out := &agentv1.CompareWordPressCopyResponse{
		More: s.More, Skipped: cleanNames(s.Skipped),
		Since: &agentv1.WordPressSince{Orders: s.Since.Orders, Comments: s.Since.Comments, People: s.Since.People, Posts: s.Since.Posts},
	}
	for _, u := range s.Units {
		if !changeID.MatchString(u.ID) || len(out.GetChanges()) == maxChanges {
			out.More++ // nobody could choose it
			continue
		}
		out.Changes = append(out.Changes, &agentv1.WordPressChange{
			Id: u.ID, Kind: clean(u.Kind, 20), Title: clean(u.Title, 200), Type: clean(u.Type, 40), State: clean(u.State, 20), From: clean(u.From, 40), To: clean(u.To, 40),
			Count: u.Count, LiveChanged: u.LiveChanged, Active: clean(u.Active, 5), Names: cleanNames(u.Names),
		})
	}
	return out
}

// compareCopy says what was changed in a copy. It runs as the live site, which
// knows its own database, and may take a while.
func (w *wordPress) compareCopy(ctx context.Context, here *agentv1.SiteSpec) *agentv1.AgentResponse {
	live, why := w.liveOf(here)
	if why != "" {
		return refusal(agentv1.AgentError_CODE_INVALID, why)
	}
	if w.busy(siteKey(live)) || w.busy(siteKey(here)) {
		return refusal(agentv1.AgentError_CODE_INVALID, "one of the two is being changed: look again when that is done")
	}
	if ready, err := w.tools(ctx, live.GetPhp().GetVersion()); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "what reads WordPress could not be installed: "+oneLine(err))
	} else if !ready {
		return refusal(agentv1.AgentError_CODE_BUSY, "the server is getting ready for WordPress: try again in a minute")
	}
	done, ok := w.begin(here.GetAccount())
	if !ok {
		return refusal(agentv1.AgentError_CODE_BUSY, "the server is reading other sites: try again in a moment")
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, wordPressReadTime)
	defer cancel()
	out, err := w.ask(ctx, live, wordPressComparer, map[string]string{"WP_COPY": here.GetDocumentRoot()})
	var says compareSays
	if err == nil && json.Unmarshal(out, &says) != nil {
		err = errors.New("its own code changes what it says")
	}
	if err != nil {
		says = compareSays{Error: "The two could not be compared: " + oneLine(err)}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CompareWordpressCopy{CompareWordpressCopy: says.message()}}
}

// heldMailID is what the names of the files with held mails look like.
var heldMailID = regexp.MustCompile(`^[0-9]{10}-[0-9a-f]{12}$`)

// heldMail is a mail as the copy's plugin wrote it down. Sendmail keeps them as
// they are.
type heldMail struct {
	At          int64    `json:"at"`
	From        string   `json:"from"`
	To          []string `json:"to"`
	Subject     string   `json:"subject"`
	Text        string   `json:"text"`
	Attachments []string `json:"attachments"`
}

// mailFolder opens the folder with a copy's held mail; nil if it has none.
func (w *wordPress) mailFolder(spec *agentv1.SiteSpec) (*os.Root, error) {
	if spec.GetCopy() == nil {
		return nil, nil
	}
	home, err := os.OpenRoot(w.procs.path(account.Home(spec.GetAccount())))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	folders := folderOf(spec)
	dir, err := home.OpenRoot(path.Join(append(slices.Clone(folders[:len(folders)-1]), sendmail.CopyFolder, sendmail.CopyMail)...))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return dir, err
}

// heldMailIDs are the held mails of a copy, the newest first.
func heldMailIDs(dir *os.Root) ([]string, error) {
	d, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(10 * maxHeldMails)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var ids []string
	for _, n := range names {
		if id, kind, _ := strings.Cut(n, "."); (kind == "json" || kind == "eml") && heldMailID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Compare(b, a) })
	return ids[:min(len(ids), maxHeldMails)], nil
}

// countHeldMail is how many mails a copy keeps.
func (w *wordPress) countHeldMail(spec *agentv1.SiteSpec) uint32 {
	dir, err := w.mailFolder(spec)
	if err != nil || dir == nil {
		return 0
	}
	defer func() { _ = dir.Close() }()
	ids, _ := heldMailIDs(dir)
	return uint32(len(ids)) //nolint:gosec // at most maxHeldMails
}

// readHeldMail answers with what a copy would have sent: all of it without the
// texts, or one mail with it.
func (w *wordPress) readHeldMail(spec *agentv1.SiteSpec, id string) *agentv1.AgentResponse {
	if spec.GetCopy() == nil {
		return refusal(agentv1.AgentError_CODE_INVALID, "the site is no copy")
	}
	if id != "" && !heldMailID.MatchString(id) {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the copy has no such mail")
	}
	out := &agentv1.ReadHeldMailResponse{}
	answer := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadHeldMail{ReadHeldMail: out}}
	dir, err := w.mailFolder(spec)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	if dir == nil {
		return answer
	}
	defer func() { _ = dir.Close() }()
	ids := []string{id}
	if id == "" {
		if ids, err = heldMailIDs(dir); err != nil {
			return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
		}
	}
	for _, one := range ids {
		m, ok := readMail(dir, one)
		if !ok {
			continue // gone by now, or not what we wrote
		}
		if id == "" {
			m.Text, m.To, m.Attachments = "", m.GetTo()[:min(len(m.GetTo()), 5)], m.GetAttachments()[:min(len(m.GetAttachments()), 5)]
		}
		out.Mails = append(out.Mails, m)
	}
	return answer
}

// readMail reads one held mail. The account may have put anything there.
func readMail(dir *os.Root, id string) (*agentv1.HeldMail, bool) {
	var m heldMail
	if b, ok := readHeld(dir, id+".json"); ok {
		if json.Unmarshal(b, &m) != nil {
			return nil, false
		}
	} else if b, ok := readHeld(dir, id+".eml"); ok {
		m = mailAsIs(id, b)
	} else {
		return nil, false
	}
	out := &agentv1.HeldMail{Id: id, From: clean(m.From, 300), Subject: clean(m.Subject, 500), Text: cleanText(m.Text, 100_000)}
	if at := time.Unix(m.At, 0); m.At > 0 && at.Year() < 3000 {
		out.HeldAt = timestamppb.New(at)
	}
	for _, t := range m.To[:min(len(m.To), 50)] {
		out.To = append(out.To, clean(t, 300))
	}
	for _, a := range m.Attachments[:min(len(m.Attachments), 50)] {
		out.Attachments = append(out.Attachments, clean(a, 200))
	}
	return out, true
}

func readHeld(dir *os.Root, name string) ([]byte, bool) {
	f, err := dir.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxHeldMail))
	return b, err == nil
}

// mailAsIs reads what sendmail kept.
func mailAsIs(id string, raw []byte) heldMail {
	line, rest, _ := bytes.Cut(raw, []byte("\r\n"))
	to, _ := strings.CutPrefix(string(line), sendmail.HeldFor+": ")
	m := heldMail{To: strings.Split(to, ", ")}
	m.At, _ = strconv.ParseInt(id[:10], 10, 64)
	e, err := mailbox.Read(rest)
	if err != nil {
		m.Text = string(rest) // it is what would have gone out, whatever it is
		return m
	}
	m.From, m.Subject, m.Text = e.Address, e.Subject, strings.TrimSpace(e.Text+"\n\n"+e.Quoted)
	if e.Name != "" {
		m.From = e.Name + " <" + e.Address + ">"
	}
	for _, f := range e.Files {
		m.Attachments = append(m.Attachments, f.Name)
	}
	return m
}

// cleanText is clean for a text of several lines.
func cleanText(s string, n int) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out strings.Builder
	for i, l := range lines {
		if i > 0 {
			out.WriteByte('\n')
		}
		if out.Len() > n {
			out.WriteString("…")
			break
		}
		out.WriteString(clean(l, 5000))
	}
	return strings.TrimSpace(out.String())
}
