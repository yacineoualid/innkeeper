// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// The module for WHMCS (ADR-0065) against the control plane, with what stands in for WHMCS.

const whmcsFolder = "../../integrations/whmcs"

// whmcs is a WHMCS that has a server with a key.
type whmcs struct {
	*hotel
	php    string
	ca     string
	server map[string]any
}

// heard is what tests/whmcs.php prints.
type heard struct {
	Result json.RawMessage
	Log    []struct {
		Action, Request, Response string
		Unmasked                  bool
	}
	Saved   map[string]string
	Written []struct {
		Table  string
		Where  map[string]any
		Values map[string]any
	}
	Printed string
}

// eachPHP runs a test with each PHP that INNKEEPER_TEST_PHPS names, or with the one that is there.
func eachPHP(t *testing.T, test func(t *testing.T, php string)) {
	t.Helper()
	names := strings.Fields(os.Getenv("INNKEEPER_TEST_PHPS"))
	if len(names) == 0 {
		names = []string{"php"}
	}
	for _, name := range names {
		php, err := exec.LookPath(name)
		switch {
		case err == nil:
			t.Run(name, func(t *testing.T) { t.Parallel(); test(t, php) })
		case os.Getenv("CI") != "":
			t.Errorf("there is no %s", name)
		default:
			t.Skipf("there is no %s", name)
		}
	}
}

func newWHMCS(t *testing.T, php string) (w *whmcs, annas things) {
	t.Helper()
	h, annas, _, _ := newShopfloor(t)
	at, err := url.Parse(h.ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	w = &whmcs{hotel: h, php: php, ca: filepath.Join(t.TempDir(), "ca.pem")}
	if err := os.WriteFile(w.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: h.ts.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	w.server = map[string]any{"serverid": 3, "serverhostname": at.Hostname(), "serverip": "192.0.2.9", "serverport": at.Port(), "serversecure": "on", "serveraccesshash": h.keys["WHMCS"] + "\n", "serverpassword": ""}
	return w, annas
}

// function has WHMCS call a function of the module.
func (w *whmcs) function(name string, params map[string]any) heard {
	w.t.Helper()
	all := maps.Clone(w.server)
	maps.Copy(all, params)
	in, err := json.Marshal(map[string]any{"function": name, "params": all})
	if err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.CommandContext(w.t.Context(), w.php, "-d", "curl.cainfo="+w.ca, "-d", "display_errors=stderr", filepath.Join(whmcsFolder, "tests/whmcs.php")) //nolint:gosec // our own
	cmd.Env, cmd.Stdin = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, bytes.NewReader(in)
	var said bytes.Buffer
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil || said.Len() > 0 {
		w.t.Fatalf("%s: %v %s", name, err, said.String())
	}
	var got heard
	if err := json.Unmarshal(out, &got); err != nil {
		w.t.Fatalf("%s: %v: %s", name, err, out)
	}
	if got.Printed != "" {
		w.t.Errorf("%s prints %q into the page", name, got.Printed)
	}
	for _, l := range got.Log {
		if l.Unmasked || strings.Contains(string(out), w.keys["WHMCS"]) || strings.Contains(l.Response, "#token=") {
			w.t.Errorf("%s: the log of WHMCS has a secret: %+v", name, l)
		}
	}
	return got
}

// says is a function's answer as a text.
func (w *whmcs) says(name string, params map[string]any) string {
	w.t.Helper()
	got := w.function(name, params)
	var s string
	if err := json.Unmarshal(got.Result, &s); err != nil {
		w.t.Fatalf("%s: %s", name, got.Result)
	}
	return s
}

func (h heard) into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(h.Result, v); err != nil {
		t.Fatalf("%v: %s", err, h.Result)
	}
}

// johns is a service that John ordered, as WHMCS hands it to a module: texts have entities.
func johns(more ...any) map[string]any {
	p := map[string]any{
		"serviceid": 4711, "userid": 12, "pid": 2, "domain": "johns-shoes.example", "username": "johnssho", "password": "x", "configoption1": "Small",
		"clientsdetails": map[string]any{"firstname": "John", "lastname": "O&#039;Neill", "companyname": "", "email": "john@shoes.example"},
	}
	for i := 0; i < len(more); i += 2 {
		p[more[i].(string)] = more[i+1] //nolint:forcetypeassert // a test's own
	}
	return p
}

func TestWHMCS(t *testing.T) { eachPHP(t, testWHMCS) }

func testWHMCS(t *testing.T, php string) {
	w, _ := newWHMCS(t, php)
	var test struct {
		Success bool
		Error   string
	}
	w.function("TestConnection", nil).into(t, &test)
	if !test.Success || test.Error != "" {
		t.Fatalf("connected: %+v", test)
	}

	// Ordered.
	got := w.function("CreateAccount", johns())
	if string(got.Result) != `"success"` || got.Saved["Username"] != "johnsshoes" || len(got.Log) != 1 || got.Log[0].Action != "CreateAccount" {
		t.Fatalf("made: %+v", got)
	}
	if owner := w.text(`SELECT u.name FROM elsewhere_clients c JOIN users u ON u.id = c.user_id WHERE c.number = '12'`); owner != "John O'Neill" {
		t.Errorf("it is %s's", owner)
	}
	shop := johns("username", "johnsshoes")
	if got := w.function("CreateAccount", shop); string(got.Result) != `"success"` || len(got.Saved) != 0 {
		t.Errorf("made again: %+v", got)
	}
	if n := w.text(`SELECT count(*)::text FROM hosting_accounts WHERE name LIKE 'johns%'`); n != "1" {
		t.Errorf("%s projects", n)
	}
	for want, p := range map[string]map[string]any{
		"Enter the plan in the module settings":       johns("configoption1", ""),
		"These are the plans: Large, Small":           johns("configoption1", "Medium"),
		"the client's email address is not one":       johns("clientsdetails", map[string]any{"firstname": "John", "email": ""}),
		"Enter the address of your panel":             johns("serverhostname", "https://panel.example.com/", "serverip", ""),
		"Enter the key of the program":                johns("serveraccesshash", ""),
		"this key is not good":                        johns("serveraccesshash", "ikp_"+strings.Repeat("x", 43)),
		"does not answer":                             johns("serverport", "1"),
		"does not answer: SSL: no alternative certif": johns("serverhostname", "localhost"),
	} {
		if got := w.says("CreateAccount", p); !strings.Contains(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// Whatever is ticked in WHMCS, nothing goes out without encryption.
	if got := w.function("TestConnection", map[string]any{"serversecure": ""}); !strings.HasPrefix(got.Log[0].Request, "GET https://") {
		t.Errorf("without SSL: %+v", got.Log)
	}

	// Another plan, not paid, paid, and ended.
	if got := w.says("ChangePackage", johns("configoption1", "large")); got != "success" {
		t.Errorf("another plan: %s", got)
	}
	if got := w.says("SuspendAccount", johns("suspendreason", "Overdue on Payment")); got != "success" {
		t.Errorf("suspended: %s", got)
	}
	project := w.text(`SELECT project_id::text FROM elsewhere_services WHERE number = '4711'`)
	if got := w.text(`SELECT kind || ' ' || reason FROM suspensions WHERE account_id = $1`, project); got != "elsewhere Overdue on Payment" {
		t.Errorf("suspended: %s", got)
	}
	var page struct {
		TemplateFile, TabOverviewModuleOutputTemplate string
		Vars                                          map[string]any
	}
	client := w.function("ClientArea", shop)
	client.into(t, &page)
	if page.Vars["innkeeper_suspended_why"] != "Overdue on Payment" || page.Vars["innkeeper_suspended"] != true || page.Vars["innkeeper_problem"] != "" || page.Vars["innkeeper_open"] != "clientarea.php?action=productdetails&id=4711&dosinglesignon=1" {
		t.Errorf("the client sees %v", page.Vars)
	}
	if page.TemplateFile != "clientarea" {
		t.Errorf("the client sees the template %q", page.TemplateFile)
	}
	if a := w.rpc("olive", "SuspendAccount", `{"id":"`+project+`","reason":"It sends spam & <b>worse</b>."}`); a.code != "" {
		t.Fatal(a)
	}
	var suspended map[string]string
	w.function("AdminServicesTabFields", shop).into(t, &suspended)
	if want := "Suspended: Overdue on Payment It sends spam &amp; &lt;b&gt;worse&lt;/b&gt;."; suspended["State in Innkeeper"] != want {
		t.Errorf("the staff see %q, want %q", suspended["State in Innkeeper"], want)
	}
	if got := w.says("UnsuspendAccount", shop); got != "WHMCS does not hold it back any more. It stays suspended in Innkeeper for another reason: It sends spam & <b>worse</b>." {
		t.Errorf("paid: %s", got)
	}
	if a := w.rpc("olive", "ResumeAccount", `{"id":"`+project+`"}`); a.code != "" {
		t.Fatal(a)
	}
	if got := w.says("UnsuspendAccount", shop); got != "success" {
		t.Errorf("paid: %s", got)
	}

	// What it uses.
	w.exec(`INSERT INTO project_samples (account_id, at, minutes, seconds, cpu, memory, processes, disk_read, disk_written, disk_used) VALUES ($1, now(), 1, 60, 0, 0, 0, 0, 0, 1572864000)`, project)
	got = w.function("UsageUpdate", nil)
	if len(got.Written) != 1 || got.Written[0].Table != "tblhosting" || got.Written[0].Where["id"] != 4711.0 || got.Written[0].Where["server"] != 3.0 || got.Written[0].Values["diskusage"] != 1500.0 {
		t.Errorf("written: %+v", got.Written)
	}
	w.function("ClientArea", shop).into(t, &page)
	if page.Vars["innkeeper_disk"] != "1.5 GB" || page.Vars["innkeeper_suspended"] != false {
		t.Errorf("the client sees %v", page.Vars)
	}
	var fields map[string]string
	w.function("AdminServicesTabFields", shop).into(t, &fields)
	if fields["Project in Innkeeper"] != `<a href="https://panel.example.com/panel/projects/`+project+`" target="_blank" rel="noopener">johnsshoes</a>, with the plan Large` || fields["State in Innkeeper"] != "It runs" {
		t.Errorf("the staff see %v", fields)
	}
	var sync struct {
		Success  bool
		Accounts []map[string]string
	}
	w.function("ListAccounts", nil).into(t, &sync)
	if !sync.Success || len(sync.Accounts) != 1 || sync.Accounts[0]["username"] != "johnsshoes" || sync.Accounts[0]["domain"] != "johns-shoes.example" || sync.Accounts[0]["email"] != "john@shoes.example" ||
		sync.Accounts[0]["product"] != "Large" || sync.Accounts[0]["status"] != "Active" || !regexp.MustCompile(`^20\d\d-\d\d-\d\d \d\d:\d\d:\d\d$`).MatchString(sync.Accounts[0]["created"]) {
		t.Errorf("what is there: %+v", sync)
	}

	// The panel.
	var on struct {
		Success              bool
		RedirectTo, ErrorMsg string
	}
	w.function("ServiceSingleSignOn", shop).into(t, &on)
	if _, at, status := w.enter(on.RedirectTo); !on.Success || status != 200 || at != project {
		t.Errorf("a click: %+v, entered %d at %s", on, status, at)
	}

	for range 2 {
		if got := w.says("TerminateAccount", shop); got != "success" {
			t.Errorf("ended: %s", got)
		}
	}
	w.function("ClientArea", shop).into(t, &page)
	if page.Vars["innkeeper_problem"] != "What it uses cannot be shown at this moment." {
		t.Errorf("the client sees %v", page.Vars)
	}
	w.function("AdminServicesTabFields", shop).into(t, &fields)
	if !strings.Contains(fields["Project in Innkeeper"], "there is no project for this service") {
		t.Errorf("the staff see %v", fields)
	}
}

// TestWHMCSMoved: an account came from cPanel, and WHMCS goes on selling it.
func TestWHMCSMoved(t *testing.T) { eachPHP(t, testWHMCSMoved) }

func testWHMCSMoved(t *testing.T, php string) {
	w, annas := newWHMCS(t, php)
	w.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('annas.example', $1, true, now())`, annas[optionsv1.Names_NAMES_SITE])
	service := johns("serviceid", 9, "userid", 77, "username", "annas", "domain", "annas.example", "clientsdetails", map[string]any{"firstname": "Anna", "lastname": "B.", "email": "anna@example.com"})
	if got := w.says("SuspendAccount", service); !strings.Contains(got, "give it to the program first") {
		t.Errorf("before it was given: %s", got)
	}
	program := w.text(`SELECT id::text FROM users WHERE name = 'WHMCS'`)
	if a := w.rpc("olive", "GiveProjects", `{"programId":"`+program+`","projectIds":["`+annas[optionsv1.Names_NAMES_PROJECT]+`"]}`); a.code != "" {
		t.Fatal(a)
	}
	var on struct {
		Success              bool
		RedirectTo, ErrorMsg string
	}
	w.function("ServiceSingleSignOn", service).into(t, &on)
	if _, at, _ := w.enter(on.RedirectTo); at != annas[optionsv1.Names_NAMES_PROJECT] {
		t.Errorf("a click: %+v leads to %s", on, at)
	}
	// Whoever has more here signs in there, and hears no error.
	service["clientsdetails"] = map[string]any{"firstname": "Olive", "email": "olive@example.com"}
	service["userid"] = 78
	w.exec(`UPDATE users SET email_confirmed_at = now() WHERE email = 'olive@example.com'`)
	w.function("ServiceSingleSignOn", service).into(t, &on)
	if u, err := url.Parse(on.RedirectTo); !on.Success || err != nil || u.Path != "/sign-in" || u.Scheme != "https" || u.Host != strings.TrimPrefix(w.ts.URL, "https://") {
		t.Errorf("a member of the staff: %+v", on)
	}
}

// TestWHMCSFiles: the module speaks only with what other programs have, too, and its template
// writes nothing that was not made safe.
func TestWHMCSFiles(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(whmcsFolder, "modules/servers/innkeeper", name)) //nolint:gosec // our own
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	module, page := read("innkeeper.php"), read("clientarea.tpl")
	var sets []string
	for _, m := range regexp.MustCompile(`'(innkeeper_[a-z_]+)' =>|vars\['(innkeeper_[a-z_]+)'\]`).FindAllStringSubmatch(module, -1) {
		sets = append(sets, m[1]+m[2])
	}
	for _, m := range regexp.MustCompile(`\{(if )?\$([a-z_]+)([^}]*)\}`).FindAllStringSubmatch(page, -1) {
		if m[1] == "" && m[3] != "|escape:'html'" {
			t.Errorf("the template writes %s as it is", m[0])
		}
		if !slices.Contains(sets, m[2]) {
			t.Errorf("nobody sets %s", m[2])
		}
	}
	var described struct{ Schema, Type, Name, License string }
	if err := json.Unmarshal([]byte(read("whmcs.json")), &described); err != nil || described.Type != "whmcs-servers" || described.Name != "innkeeper" || described.License != "Apache-2.0" {
		t.Errorf("whmcs.json: %v %+v", err, described)
	}
	if strings.Contains(module, "/rpc/") || strings.Contains(module, "'http://") {
		t.Error("the module goes another way than programs do")
	}
}
