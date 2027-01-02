// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed" // for the scripts
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/pagelook"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// WordPress in PHP sites, whoever installed it (ADR-0027, decisions 6 to 8).
// Everything that reads or changes a site runs its code, so it runs as the
// account, in its cage. The site can answer whatever it likes: the agent
// limits how long and how much, and cleans it.

const (
	// wordPressTicketLifetime is how long a sign-in waits for its browser.
	wordPressTicketLifetime = time.Minute
	// wordPressReadTime is how long a site may take to describe itself; the
	// request's own time is a bit longer.
	wordPressReadTime = 45 * time.Second
	// maxWordPressAnswer is the most that is read of what a site says.
	maxWordPressAnswer = 512 << 10
	// maxWordPressReads is how many sites are read at once, so that slow
	// ones leave the server's other requests alone. Each account has one.
	maxWordPressReads = 4
	// maxExtensions is the most plugins, or themes, that are listed.
	maxExtensions = 500
)

//go:embed wordpress-read.sh
var wordPressReader string

// wordPressCommon stands before the scripts that change a WordPress.
//
//go:embed wordpress-common.sh
var wordPressCommon string

//go:embed wordpress-change.sh
var wordPressChange string

// wordPressChanger changes a site's WordPress.
var wordPressChanger = wordPressCommon + wordPressChange

// wordPressSignIn makes a ticket's file and says where WordPress is. The
// login must be an administrator's.
const wordPressSignIn = `set -euo pipefail
echo "$WP_MARK"
cd -- "$WP_ROOT"
wp() { php -d memory_limit=512M "$WP_CLI" --path="$PWD" --no-color --skip-plugins --skip-themes "$@" 2>/dev/null; }
[[ " $(wp user get "$WP_LOGIN" --field=roles | tr ',' ' ') " == *" administrator "* ]] || exit 3
umask 077
mkdir -p "$HOME/.innkeeper/wordpress-tickets"
find "$HOME/.innkeeper/wordpress-tickets" -type f -mmin +5 -delete
printf '%s' "$WP_TICKET_BODY" >"$HOME/.innkeeper/wordpress-tickets/$WP_TICKET_NAME"
wp option get siteurl
`

// extensionName is what the names of plugins and themes that are updated
// look like: they go on command lines.
var extensionName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)

// wordPress answers the control plane's requests on sites' WordPress.
type wordPress struct {
	procs *processes
	wpCLI func(ctx context.Context) error
	// run runs a service as an account in its cage and returns what it
	// prints; tests replace it.
	run func(ctx context.Context, uid uint32, s cage.Service) ([]byte, error)
	// probe asks a site for its home page.
	probe func(ctx context.Context, host string) homePage
	// lookAt looks at some of a site's pages, before or after a change (ADR-0088).
	lookAt func(ctx context.Context, host string, p pagelook.Pages, after bool) []pagelook.Seen
	// settle is how long PHP may still run the code from before a change, and
	// poll how often the agent looks at a job.
	settle, poll time.Duration
	// copying says whether a copy of a site is being made; nil in some tests.
	copying func(ctx context.Context, acct, site string) bool
	// wake tells the background that there is a new job.
	wake chan struct{}
	now  func() time.Time
	log  *slog.Logger

	objects func(kind string) []*agentv1.DesiredObject

	mu sync.Mutex
	// reading has the accounts whose sites are being read.
	reading map[string]bool
	// getting is the PHP versions whose tools are being installed, and got
	// what became of the last try.
	getting map[string]bool
	got     map[string]error
	// jobs are the sites' last changes, by "<account>-<site>".
	jobs map[string]*wordPressState
}

func newWordPress(procs *processes) *wordPress {
	w := &wordPress{
		procs: procs, probe: probeWordPress, lookAt: lookAtPages, settle: 3 * time.Second, poll: time.Second, wake: make(chan struct{}, 1), now: time.Now, log: slog.Default(),
		wpCLI: func(context.Context) error { return errors.New("no WP-CLI") },
	}
	if m, ok := procs.runtimes.(*runtimes.Manager); ok {
		w.wpCLI = func(ctx context.Context) error { return m.EnsureTool(ctx, runtimes.WPCLI) }
	}
	w.run = w.runInCage
	return w
}

// find returns a PHP site of this node's desired state.
func (w *wordPress) find(acct, name string) *agentv1.SiteSpec {
	if w.objects == nil {
		return nil
	}
	for _, o := range w.objects(site.Kind) {
		if spec, bad := siteOf(o); bad == nil && !o.GetDeleted() && spec.GetKind() == site.KindPHP && spec.GetAccount() == acct && spec.GetName() == name {
			return spec
		}
	}
	return nil
}

func siteKey(spec *agentv1.SiteSpec) string { return spec.GetAccount() + "-" + spec.GetName() }

// answer answers the requests on WordPress; false for any other.
func (w *wordPress) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	var acct, name string
	switch r := req.GetBody().(type) {
	case *agentv1.AgentRequest_ReadWordpress:
		acct, name = r.ReadWordpress.GetAccount(), r.ReadWordpress.GetSite()
	case *agentv1.AgentRequest_SignInWordpress:
		acct, name = r.SignInWordpress.GetAccount(), r.SignInWordpress.GetSite()
	case *agentv1.AgentRequest_StartWordpressJob:
		acct, name = r.StartWordpressJob.GetAccount(), r.StartWordpressJob.GetSite()
	case *agentv1.AgentRequest_ReadWordpressJob:
		acct, name = r.ReadWordpressJob.GetAccount(), r.ReadWordpressJob.GetSite()
	case *agentv1.AgentRequest_ReadHeldMail:
		acct, name = r.ReadHeldMail.GetAccount(), r.ReadHeldMail.GetSite()
	case *agentv1.AgentRequest_CompareWordpressCopy:
		acct, name = r.CompareWordpressCopy.GetAccount(), r.CompareWordpressCopy.GetSite()
	default:
		return nil, false
	}
	spec := w.find(acct, name)
	if spec == nil {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the project has no such PHP site on this server"), true
	}
	if !w.procs.isRoot() || !w.procs.units.Running() {
		return refusal(agentv1.AgentError_CODE_FAILED, "the agent needs root and systemd for this"), true
	}
	if r := req.GetReadHeldMail(); r != nil {
		return w.readHeldMail(spec, r.GetId()), true
	}
	if r := req.GetReadWordpressJob(); r != nil {
		return w.readJob(ctx, spec), true
	}
	present, err := w.present(spec)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err)), true
	}
	if !present {
		if req.GetReadWordpress() != nil {
			if !w.busy(siteKey(spec)) {
				w.reopen(ctx, spec)
			}
			return readAnswer(&agentv1.ReadWordPressResponse{Absent: true}), true
		}
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the site has no WordPress"), true
	}
	ready, err := w.tools(ctx, spec.GetPhp().GetVersion())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "what reads WordPress could not be installed: "+oneLine(err)), true
	}
	if !ready {
		if req.GetReadWordpress() != nil {
			return readAnswer(&agentv1.ReadWordPressResponse{Preparing: true}), true
		}
		return refusal(agentv1.AgentError_CODE_INVALID, "the server is getting ready for WordPress: try again in a minute"), true
	}
	switch r := req.GetBody().(type) {
	case *agentv1.AgentRequest_ReadWordpress:
		return w.read(ctx, spec, r.ReadWordpress.GetRefresh()), true
	case *agentv1.AgentRequest_SignInWordpress:
		return w.signIn(ctx, spec, r.SignInWordpress.GetLogin()), true
	case *agentv1.AgentRequest_StartWordpressJob:
		return w.startJob(ctx, spec, r.StartWordpressJob), true
	case *agentv1.AgentRequest_CompareWordpressCopy:
		return w.compareCopy(ctx, spec), true
	}
	return nil, false
}

func readAnswer(r *agentv1.ReadWordPressResponse) *agentv1.AgentResponse {
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadWordpress{ReadWordpress: r}}
}

// present reports whether a site has WordPress in its document root. It is
// asked for every PHP site that the panel shows, so it runs nothing.
func (w *wordPress) present(spec *agentv1.SiteSpec) (bool, error) {
	home, err := os.OpenRoot(w.procs.path(account.Home(spec.GetAccount())))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = home.Close() }()
	for _, name := range []string{"wp-load.php", "wp-includes/version.php"} {
		fi, err := home.Lstat(path.Join(path.Join(folderOf(spec)...), name))
		if err != nil || !fi.Mode().IsRegular() {
			return false, nil //nolint:nilerr // not there, or not to be reached
		}
	}
	return true, nil
}

// tools reports whether the command-line PHP of a site and WP-CLI are there.
// If not, it has them installed beside the request, which could not wait.
func (w *wordPress) tools(ctx context.Context, php string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.getting[php] {
		return false, nil
	}
	there := func(p string) bool {
		_, err := os.Stat(w.procs.path(p))
		return err == nil
	}
	if there(runtimes.Bin("php-"+php)+"/php") && there(runtimes.WPCLI) {
		return true, nil
	}
	if err := w.got[php]; err != nil {
		delete(w.got, php) // said once; the next request tries again
		return false, err
	}
	if w.getting == nil {
		w.getting, w.got = map[string]bool{}, map[string]error{}
	}
	w.getting[php] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
		defer cancel()
		err := w.procs.runtimes.Ensure(ctx, "php-"+php)
		if err == nil {
			err = w.wpCLI(ctx)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.getting, php)
		w.got[php] = err
	}()
	return false, nil
}

// service is a script to run in a site's document root.
func (w *wordPress) service(spec *agentv1.SiteSpec, script string, env map[string]string) cage.Service {
	folder := spec.GetDocumentRoot()
	all := map[string]string{
		"WP_ROOT": folder,
		"PATH":    runtimes.Bin("php-"+spec.GetPhp().GetVersion()) + ":" + cage.DefaultPath,
		"WP_CLI":  runtimes.WPCLI,
		"WP_SITE": spec.GetName(),
	}
	for k, v := range env {
		all[k] = v
	}
	return cage.Service{Command: script, Folder: folder, Env: all}
}

// ask runs a script in a site and returns what it prints after its mark. It
// runs in a login shell, whose profile is the project's and may print too.
func (w *wordPress) ask(ctx context.Context, spec *agentv1.SiteSpec, script string, env map[string]string) ([]byte, error) {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // never fails
	mark := hex.EncodeToString(raw)
	s := w.service(spec, script, env)
	s.Env["WP_MARK"] = mark
	out, err := w.run(ctx, spec.GetUid(), s)
	if err != nil {
		return nil, err
	}
	_, answer, ok := bytes.Cut(out, []byte(mark+"\n"))
	if !ok {
		return nil, errors.New("it did not start")
	}
	return answer, nil
}

// runInCage runs a service as an account, in its cage and its slice, until it
// ends or the context does.
func (w *wordPress) runInCage(ctx context.Context, uid uint32, s cage.Service) ([]byte, error) {
	id := make([]byte, 6)
	_, _ = rand.Read(id)                                                                                              // never fails
	sh := inCage(systemdManager{root: "/"}, uid, "innkeeper-wpread-"+hex.EncodeToString(id), "TERM=dumb", "-service") //nolint:contextcheck // it stops its scope even when ctx is over
	sh.cmd.Stdin = bytes.NewReader(s.Marshal())
	out := &limitedBuffer{max: maxWordPressAnswer}
	sh.cmd.Stdout = out
	// What the site's code leaves running may keep the pipe open.
	sh.cmd.WaitDelay = time.Second
	if err := sh.cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- sh.cmd.Wait() }()
	defer sh.stop()
	select {
	case err := <-done:
		if out.over {
			return nil, errors.New("it says more than can be read")
		}
		return out.Bytes(), err
	case <-ctx.Done():
		sh.stop() // the whole scope, whatever the site's code started
		<-done    //nolint:errcheck // it was stopped
		return nil, fmt.Errorf("it did not answer within %d seconds", int(wordPressReadTime.Seconds()))
	}
}

// limitedBuffer keeps the first bytes written to it, and takes the rest.
type limitedBuffer struct {
	bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.over = true
		_, _ = b.Buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// begin takes one of the places for reading sites; done gives it back. It
// reports false if they are taken.
func (w *wordPress) begin(acct string) (done func(), ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reading[acct] || len(w.reading) >= maxWordPressReads {
		return nil, false
	}
	if w.reading == nil {
		w.reading = map[string]bool{}
	}
	w.reading[acct] = true
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.reading, acct)
	}, true
}

// wordPressSays is what the reader prints.
type wordPressSays struct {
	Version      string `json:"version"`
	NewVersion   string `json:"new_version"`
	Home         string `json:"home"`
	SiteURL      string `json:"site_url"`
	Error        string `json:"error"`
	Translations bool   `json:"translations"`
	Plugins      []extensionSays
	Themes       []extensionSays
	// Held is what the plugin of a copy says.
	Held *struct {
		PaymentsInTest []string `json:"payments_in_test"`
		PaymentsHeld   []string `json:"payments_held"`
	} `json:"held"`
	Administrators []struct {
		Login       string `json:"login"`
		DisplayName string `json:"display_name"`
	}
}

type extensionSays struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Version    string `json:"version"`
	NewVersion string `json:"new_version"`
	Active     bool   `json:"active"`
}

func (w *wordPress) read(ctx context.Context, spec *agentv1.SiteSpec, refresh bool) *agentv1.AgentResponse {
	if w.busy(siteKey(spec)) {
		return refusal(agentv1.AgentError_CODE_INVALID, "the site's WordPress is being changed")
	}
	done, ok := w.begin(spec.GetAccount())
	if !ok {
		return refusal(agentv1.AgentError_CODE_BUSY, "the server is reading other sites: try again in a moment")
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, wordPressReadTime)
	defer cancel()
	env := map[string]string{}
	if refresh {
		env["WP_REFRESH"] = "yes"
	}
	out, err := w.ask(ctx, spec, wordPressReader, env)
	var says wordPressSays
	if err == nil && json.Unmarshal(out, &says) != nil {
		err = errors.New("its own code changes what it says")
	}
	if err != nil {
		// The site is there, and does not say what it is.
		return readAnswer(&agentv1.ReadWordPressResponse{Error: "The site did not say what it runs: " + clean(oneLine(err), 300)})
	}
	w.reopen(ctx, spec) // someone may have mended it by hand
	m := says.message()
	if m.GetHeld() != nil {
		m.Held.Mails = w.countHeldMail(spec)
	}
	return readAnswer(m)
}

// message is what a site says of itself, cleaned.
func (s wordPressSays) message() *agentv1.ReadWordPressResponse {
	m := &agentv1.ReadWordPressResponse{
		Version: clean(s.Version, 40), NewVersion: clean(s.NewVersion, 40), Home: clean(s.Home, 300), SiteUrl: clean(s.SiteURL, 300),
		Error: clean(s.Error, 600), Translations: s.Translations, Plugins: extensions(s.Plugins), Themes: extensions(s.Themes),
	}
	if s.Held != nil {
		m.Held = &agentv1.WordPressHeld{PaymentsInTest: cleanNames(s.Held.PaymentsInTest), PaymentsHeld: cleanNames(s.Held.PaymentsHeld)}
	}
	for _, a := range s.Administrators[:min(len(s.Administrators), 50)] {
		if a.Login != "" && clean(a.Login, 60) == a.Login { // else nobody could sign in as them
			m.Administrators = append(m.Administrators, &agentv1.WordPressAdministrator{Login: a.Login, DisplayName: clean(a.DisplayName, 100)})
		}
	}
	return m
}

func cleanNames(in []string) []string {
	var out []string
	for _, n := range in[:min(len(in), 50)] {
		if n = clean(n, 100); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func extensions(in []extensionSays) []*agentv1.WordPressExtension {
	var out []*agentv1.WordPressExtension
	for _, e := range in[:min(len(in), maxExtensions)] {
		m := &agentv1.WordPressExtension{Name: clean(e.Name, 100), Title: clean(e.Title, 200), Version: clean(e.Version, 40), NewVersion: clean(e.NewVersion, 40), Active: e.Active}
		if !extensionName.MatchString(m.GetName()) {
			m.NewVersion = "" // it cannot be named in an update
		}
		if m.GetTitle() == "" {
			m.Title = m.GetName()
		}
		out = append(out, m)
	}
	return out
}

// clean makes a text of one line, without what cannot be shown, of at most n
// characters.
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == utf8.RuneError:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n]) + "…"
	}
	return s
}

// signIn makes a ticket for one administrator of a site's WordPress.
func (w *wordPress) signIn(ctx context.Context, spec *agentv1.SiteSpec, login string) *agentv1.AgentResponse {
	if w.busy(siteKey(spec)) {
		return refusal(agentv1.AgentError_CODE_INVALID, "the site's WordPress is being changed: sign in when that is done")
	}
	if login == "" || clean(login, 60) != login || strings.HasPrefix(login, "-") {
		return refusal(agentv1.AgentError_CODE_INVALID, "the login is not valid")
	}
	// Letters and digits alone. The ticket goes through the filter for attacks, if the site has it, and
	// that takes a digit before two hyphens for the end of a question to a database.
	ticket := (rand.Text() + rand.Text())[:43]
	sum := sha256.Sum256([]byte(ticket))
	expires := w.now().Add(wordPressTicketLifetime).Truncate(time.Second)
	body, err := json.Marshal(map[string]any{"login": login, "expires": expires.Unix(), "root": spec.GetDocumentRoot()})
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, wordPressReadTime)
	defer cancel()
	out, err := w.ask(ctx, spec, wordPressSignIn, map[string]string{
		"WP_LOGIN": login, "WP_TICKET_NAME": hex.EncodeToString(sum[:]), "WP_TICKET_BODY": string(body),
	})
	if err != nil {
		if code, ok := errors.AsType[interface {
			error
			ExitCode() int
		}](err); ok && code.ExitCode() == 3 {
			return refusal(agentv1.AgentError_CODE_NOT_FOUND, "WordPress has no administrator "+login)
		}
		return refusal(agentv1.AgentError_CODE_FAILED, "WordPress could not be asked: "+clean(oneLine(err), 300))
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_SignInWordpress{SignInWordpress: &agentv1.SignInWordPressResponse{
		Ticket: ticket, ExpiresAt: timestamppb.New(expires), SiteUrl: clean(string(out), 300),
	}}}
}

// checkUpdate says what is wrong with an update's names, or returns "".
func checkUpdate(u *agentv1.WordPressUpdate) string {
	names := slices.Concat(u.GetPlugins(), u.GetThemes())
	switch {
	case !u.GetCore() && !u.GetTranslations() && len(names) == 0:
		return "nothing to update was chosen"
	case len(names) > maxExtensions:
		return "too much to update was chosen"
	}
	for _, n := range names {
		if !extensionName.MatchString(n) {
			return "a plugin or theme has a name that cannot be used"
		}
	}
	return ""
}

// checkMove says what is wrong with an address to move to, or returns "". It
// must be one that the site has.
func checkMove(spec *agentv1.SiteSpec, to string) string {
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "https" || u.String() != "https://"+u.Host || !slices.Contains(servingHosts(spec), u.Host) {
		return "the address is not one of the site"
	}
	return ""
}

// servingHosts are the hosts that a site answers on, the primary first, but for
// a name that stands for all below a domain.
func servingHosts(spec *agentv1.SiteSpec) []string {
	var out []string
	for _, d := range spec.GetDomains() {
		if _, below := site.AllBelow(d.GetName()); !below && d.GetRedirectTo() == "" {
			out = append(out, d.GetName())
		}
	}
	return out
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

// stateFile is where a site's last change is noted, for after a restart.
func (w *wordPress) stateFile(key string) string {
	return w.procs.path(filepath.Join(wordPressDir, key+".state"))
}

// readTo reads at most n bytes of a file of the agent's own.
func readTo(name string, n int64) ([]byte, error) {
	f, err := os.Open(name) //nolint:gosec // a path the agent builds
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, n))
}
