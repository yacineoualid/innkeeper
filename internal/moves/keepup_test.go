// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

const (
	hisKey  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZSB6PTUmtQXFJ0Wb4mMyDpNKqxnQ3H3f4Qf7yqXyZL"
	newHash = "$6$andersherum$woMTlE9pnaJpLbTRiKtAAbK.k.ynhTlLVN7WQ..3Hlclrdt/uh.7WjTYKcDTIE4dVI7T.7EFpWqaxgaWJNu/h0" //nolint:gosec // nobody has this password
)

// busy is an account with something of everything.
func busy() cpmovetest.Account {
	return cpmovetest.Account{
		User: "anna", Domain: "anna.example", Subs: []string{"shop"}, PHP: "ea-php82", Contact: "x@example.org", Plan: "small", Owner: "root", Home: "/home2/anna",
		Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 3}}, Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2, Quota: 1 << 30}, {Name: "old", Messages: 1}},
		Forwards: map[string]string{"sales@anna.example": "info@anna.example", "team@anna.example": "a@else.example"},
		Jobs:     []string{"*/5 * * * * /home2/anna/tick.sh", "0 3 * * * /home2/anna/night.sh"}, SSHKeys: []string{oneKey + " laptop"}, FTP: []string{"camera"},
	}
}

// fetched has what has changed fetched, and returns what is said of it.
func (b *bed) fetched(s oldServers, id, move string) []string {
	b.t.Helper()
	b.now = b.now.Add(time.Hour)
	at := b.now
	if _, err := s.FetchChanges(b.owner, &movesv1.FetchChangesRequest{Id: id, Users: []string{"anna"}}); err != nil {
		b.t.Fatal(err)
	}
	b.steps(6)
	got := b.get(move, nil)
	if got.GetMove().GetState() != movesv1.MoveState_MOVE_STATE_MOVED || got.GetMove().GetProblem() != "" {
		b.t.Fatalf("%v", got.GetMove())
	}
	var out []string
	for _, c := range got.GetChanges() {
		if c.GetNoticedAt().AsTime().Equal(at) {
			out = append(out, fmt.Sprintf("%s %s: %s", strings.ToLower(strings.TrimPrefix(c.GetNews().String(), "MOVE_NEWS_")), c.GetName(), c.GetText()))
		}
	}
	return out
}

// mails gives the server these roles, and those for mail.
func (b *bed) mails(roles string) {
	b.t.Helper()
	b.exec(`UPDATE nodes SET roles = ('{' || $1 || ',mail-mx,mail-store,mail-out}')::text[], facts = '{"hostname":"host1.host.example"}'`, roles)
}

func (b *bed) is(what, sql, want string) {
	b.t.Helper()
	if got := b.text(sql); got != want {
		b.t.Errorf("%s: %s, and not %s", what, got, want)
	}
}

const (
	sitesHere = `SELECT string_agg(s.name || ' ' || s.folder || ' ' || s.php_version || ' ' || (s.lock_sha256 IS NOT NULL) || ' ' || (SELECT string_agg(d.name, '+' ORDER BY d.is_primary DESC, d.name COLLATE "C") FROM site_domains d WHERE d.site_id = s.id), ', ' ORDER BY s.name) FROM sites s WHERE s.removed_at IS NULL`
	usersHere = `SELECT string_agg(u.name || ' ' || (SELECT string_agg(d.name || ':' || g.preset, '+' ORDER BY d.name) FROM database_grants g JOIN databases d ON d.id = g.database_id WHERE g.user_id = u.id), ', ' ORDER BY u.name) FROM database_users u WHERE u.removed_at IS NULL`
	jobsHere  = `SELECT string_agg(name || ' ' || schedule || ' ' || command || ' ' || stopped, ', ' ORDER BY name) FROM processes WHERE removed_at IS NULL`
	boxesHere = `SELECT string_agg(b.name || ' ' || b.size_bytes || ' ' || coalesce((SELECT string_agg(p.name || ' ' || substr(p.hash, 11, 5), '+') FROM mail_passwords p WHERE p.mailbox_id = b.id), '-'), ', ' ORDER BY b.name) FROM mailboxes b`
	namesHere = `SELECT string_agg(name || ' to ' || array_to_string(leads_to, '+'), ', ' ORDER BY name) FROM mail_addresses`
	ftpHere   = `SELECT string_agg(login || ' ' || folder || ' ' || substr(hash, 4, 4), ', ' ORDER BY login) FROM ftp_accounts`
)

// TestKeepUp has things made, changed and removed on the old server while its project
// waits here to go live.
func TestKeepUp(t *testing.T) {
	b, s, id := newOldBed(t, busy(), person("other", "taken.example"))
	b.exec(`UPDATE installation SET answers = '{"identity": {"nameservers": "NAMESERVERS_OWN", "nameserverNames": ["ns1.host.example", "ns2.host.example"]}}'`)
	b.mails("web,dns")
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}, TimeZone: "Europe/Paris"}); err != nil {
		t.Fatal(err)
	}
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3}
	b.steps(6)
	move := b.text(`SELECT id::text FROM moves`)
	b.is("sites", sitesHere, "anna-example public_html 8.2 true anna.example+www.anna.example, shop-anna-example public_html/shop 8.2 true shop.anna.example+www.shop.anna.example")
	b.is("jobs", jobsHere, "night 0 3 * * * /home2/anna/night.sh true, tick */5 * * * * /home2/anna/tick.sh true")
	b.is("mailboxes", boxesHere, "info 1073741824 From the old server inkpf, old 1073741824 From the old server inkpf")
	records := `SELECT jsonb_array_length(v.records)::text FROM zone_versions v JOIN zones z ON z.id = v.zone_id AND z.version = v.number`
	n := b.text(records)

	// Nothing has changed.
	const events = `SELECT count(*)::text FROM audit_events WHERE action NOT LIKE 'moves.%'`
	before := b.text(events)
	if got := b.fetched(s, id, move); len(got) != 0 {
		t.Errorf("nothing is new: %q", got)
	}
	b.is("events", events, before)

	// A busy week.
	a := busy()
	a.Addons, a.Parked = []string{"second.example", "taken.example"}, []string{"anna2.example"}
	a.Databases = append(a.Databases, cpmovetest.Database{Name: "blog", Password: "blogger", Rows: 1})
	a.Databases[0].Password = "newer"
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 5, Quota: 2 << 30}, {Name: "news", Messages: 1}}
	a.Forwards = map[string]string{"sales@anna.example": "news@anna.example", "help@anna.example": "info@anna.example"}
	a.Jobs = []string{"*/10 * * * * /home2/anna/tick.sh", "0 4 * * * /home2/anna/other.sh"}
	a.SSHKeys = []string{hisKey + " desk"}
	a.FTP = []string{"camera", "printer"}
	a.Files = map[string]string{"homedir/etc/anna.example/shadow": "info:" + newHash + ":19000::::::\nnews:" + newHash + ":19000::::::\n"}
	b.old.accounts["anna"] = a
	// Somebody else has one of the new domains here.
	b.old.results["other"] = &agentv1.MoveResult{Files: 1}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"other"}}); err != nil {
		t.Fatal(err)
	}
	b.steps(6)
	got := b.fetched(s, id, move)
	for _, w := range []string{
		"new second.example: In second.example, with PHP 8.2. It is closed to visitors until the project goes live.",
		"new anna2.example: The site anna.example has it, too.",
		"refused taken.example: The project other has it. It comes along once it is free there. Its files come along, in taken.example.",
		"new anna_blog: It comes with its data.", "new anna_blog: It has its password.", "changed anna_shop: It has another password there, and has it here, too.",
		"new news@anna.example: It has its password.", "changed info@anna.example: It has another password there, and has it here, too.",
		"gone old@anna.example: It is no longer there. Here it stays, with its mail, until you remove it.",
		"changed sales@anna.example: It leads to news@anna.example now.", "new help@anna.example: It leads to info@anna.example.", "gone team@anna.example: It no longer leads to others there. Here it does, until you remove that.",
		"changed tick: It runs at */10 * * * * (Europe/Paris) now, instead of */5 * * * *.", "new other: At 0 4 * * * (Europe/Paris). It is stopped until the project goes live.",
		"gone night: It is no longer there. Here it runs once the project is live, unless you remove it.",
		"new desk: Ed25519", "gone laptop: It is no longer there. Here it still lets somebody in: remove it if that is not wanted.",
		"new printer@anna.example: It has its password.",
	} {
		if !slices.Contains(got, w) {
			t.Errorf("not said: %s", w)
		}
	}
	if t.Failed() {
		t.Logf("said:\n%s", strings.Join(got, "\n"))
	}
	b.is("sites", sitesHere+` AND s.name <> 'taken-example'`, "anna-example public_html 8.2 true anna.example+anna2.example+www.anna.example+www.anna2.example, second-example second.example 8.2 true second.example+www.second.example, shop-anna-example public_html/shop 8.2 true shop.anna.example+www.shop.anna.example")
	b.is("users", usersHere+` AND u.name LIKE 'anna%'`, "anna_blog anna_blog:all, anna_shop anna_shop:all")
	b.is("their passwords", `SELECT string_agg(verifier, ' ' ORDER BY name) FROM database_users WHERE name LIKE 'anna%'`, cpmovetest.HashMySQL("blogger")+" "+cpmovetest.HashMySQL("newer"))
	b.is("jobs", jobsHere, "night 0 3 * * * /home2/anna/night.sh true, other 0 4 * * * /home2/anna/other.sh true, tick */10 * * * * /home2/anna/tick.sh true")
	b.is("mailboxes", boxesHere, "info 2147483648 From the old server ander, news 1073741824 From the old server ander, old 1073741824 From the old server inkpf")
	b.is("addresses", namesHere, "help to info@anna.example, sales to news@anna.example, team to a@else.example")
	b.is("FTP", ftpHere+` WHERE login <> 'other'`, "anna  inkp, camera@anna.example public_html/camera inkp, printer@anna.example public_html/printer inkp")
	b.is("zones", `SELECT string_agg(name, ' ' ORDER BY name COLLATE "C") FROM zones`, "anna.example anna2.example second.example taken.example")
	b.is("the same records", records+` AND z.name = 'anna.example'`, n)
	q := b.old.asked[len(b.old.asked)-1]
	var boxes, databases []string
	for _, m := range q.GetMailboxes() {
		boxes = append(boxes, m.GetAddress()+" from "+m.GetName())
	}
	for _, d := range q.GetDatabases() {
		databases = append(databases, d.GetTo())
	}
	slices.Sort(boxes)
	slices.Sort(databases)
	if !q.GetAgain() || strings.Join(boxes, ", ") != "info@anna.example from anna.example/info, news@anna.example from anna.example/news" || strings.Join(databases, ", ") != "anna_blog, anna_shop" {
		t.Errorf("the server was asked for %v and %v", boxes, databases)
	}

	// The next time, only what still cannot come is said again. What was removed here stays
	// removed, and what was changed here stays so.
	b.exec(`DELETE FROM mailboxes WHERE name = 'news'`)
	b.exec(`UPDATE sites SET removed_at = now() WHERE name = 'second-example'`)
	b.exec(`UPDATE mail_addresses SET leads_to = '{me@here.example}' WHERE name = 'sales'`)
	b.exec(`UPDATE database_users SET verifier = $1 WHERE name = 'anna_shop'`, cpmovetest.HashMySQL("mine"))
	a.Databases[0].Password = "newest"
	a.Forwards["sales@anna.example"] = "old@anna.example"
	b.old.accounts["anna"] = a
	got = b.fetched(s, id, move)
	want := []string{
		"changed anna_shop: It has another password there. Here somebody gave it one, which stays.",
		"changed sales@anna.example: It leads to old@anna.example there. Here somebody changed it, and it stays so.",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("then: %q", got)
	}
	b.is("the user", `SELECT verifier FROM database_users WHERE name = 'anna_shop'`, cpmovetest.HashMySQL("mine"))
	b.is("the address", `SELECT leads_to[1] FROM mail_addresses WHERE name = 'sales'`, "me@here.example")
	b.is("the mailbox", `SELECT count(*)::text FROM mailboxes WHERE name = 'news'`, "0")
	if boxes := b.old.asked[len(b.old.asked)-1].GetMailboxes(); len(boxes) != 1 || boxes[0].GetAddress() != "info@anna.example" {
		t.Errorf("mail for a mailbox that was removed here: %v", boxes)
	}

	// The domain is free by now, and something that was away is back.
	b.exec(`DELETE FROM site_domains WHERE name LIKE '%taken.example'`)
	a.Files["homedir/etc/anna.example/shadow"] += "old:" + b.text(`SELECT substr(hash, 8) FROM mail_passwords p JOIN mailboxes m ON m.id = p.mailbox_id WHERE m.name = 'old'`) + ":19000::::::\n"
	a.Mailboxes = append(a.Mailboxes, cpmovetest.Mailbox{Name: "old", Messages: 1})
	b.old.accounts["anna"] = a
	got = b.fetched(s, id, move)
	if !slices.ContainsFunc(got, func(x string) bool { return strings.HasPrefix(x, "new taken.example: In taken.example") }) || slices.ContainsFunc(got, func(x string) bool { return strings.Contains(x, " old@") }) {
		t.Errorf("at last: %q", got)
	}
	if boxes := b.old.asked[len(b.old.asked)-1].GetMailboxes(); len(boxes) != 2 {
		t.Errorf("mail for the one that is back: %v", boxes)
	}

	// All of it goes live, and nothing is kept of the passwords.
	if _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: move}); err != nil {
		t.Fatal(err)
	}
	b.is("closed sites", `SELECT count(*)::text FROM sites WHERE account_id = (SELECT id FROM hosting_accounts WHERE name = 'anna') AND lock_sha256 IS NOT NULL AND removed_at IS NULL`, "0")
	b.is("stopped jobs", `SELECT count(*)::text FROM processes WHERE stopped`, "0")
	b.is("what is kept", `SELECT ((had_sealed IS NULL) AND (order_sealed IS NULL))::text FROM moves WHERE old_user = 'anna'`, "true")
}

// TestKeepUpLimits has a plan that is too small for what is new.
func TestKeepUpLimits(t *testing.T) {
	b, s, id := newOldBed(t, busy())
	b.mails("web")
	b.confirmed(s, id)
	if _, err := s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"small"}}); err != nil {
		t.Fatal(err)
	}
	b.exec(`UPDATE plan_limits SET most = 1 WHERE kind = 'databases'`)
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}}); err != nil {
		t.Fatal(err)
	}
	// It does not end well, and somebody tries it again. What is new comes then, too.
	b.old.results["anna"] = &agentv1.MoveResult{Problem: "The disk is full."}
	b.steps(6)
	move := b.text(`SELECT id::text FROM moves`)
	a := busy()
	a.Databases = append(a.Databases, cpmovetest.Database{Name: "blog", Password: "blogger", Rows: 1})
	a.Mailboxes = append(a.Mailboxes, cpmovetest.Mailbox{Name: "news", Messages: 1})
	b.old.accounts["anna"] = a
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3}
	if _, err := b.s.TryAgain(b.owner, &movesv1.TryAgainRequest{Id: move}); err != nil {
		t.Fatal(err)
	}
	b.steps(6)
	got := b.get(move, nil)
	said := map[string]string{}
	for _, c := range got.GetChanges() {
		said[c.GetPart().String()+" "+c.GetName()] = c.GetNews().String() + " " + c.GetText()
	}
	if got.GetMove().GetState() != movesv1.MoveState_MOVE_STATE_MOVED || !strings.HasPrefix(said["MOVE_PART_DATABASES anna_blog"], "MOVE_NEWS_REFUSED ") || !strings.HasPrefix(said["MOVE_PART_USERS anna_blog"], "MOVE_NEWS_NEW") || !strings.HasPrefix(said["MOVE_PART_MAIL news@anna.example"], "MOVE_NEWS_NEW") {
		t.Errorf("%v\n%v", got.GetMove(), said)
	}
	if q := b.old.asked[len(b.old.asked)-1]; q.GetAgain() || len(q.GetDatabases()) != 1 || len(q.GetMailboxes()) != 3 {
		t.Errorf("%v", q)
	}
	b.is("databases", `SELECT string_agg(name, ' ') FROM databases`, "anna_shop")
	// With a larger plan, the database comes, and its user has rights to it.
	b.exec(`UPDATE plan_limits SET most = 5 WHERE kind = 'databases'`)
	b.fetched(s, id, move)
	b.is("databases", `SELECT string_agg(name, ' ' ORDER BY name) FROM databases`, "anna_blog anna_shop")
	b.is("users", usersHere, "anna_blog anna_blog:all, anna_shop anna_shop:all")
	if _, err := b.s.TryAgain(b.owner, &movesv1.TryAgainRequest{Id: move}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("it is here: %v", err)
	}
}

// TestKeepUpSettings changes how things are there: PHP, records of the DNS, and whether the
// account is suspended.
func TestKeepUpSettings(t *testing.T) {
	b, s, id := newOldBed(t, busy())
	b.exec(`UPDATE installation SET answers = '{"identity": {"nameservers": "NAMESERVERS_OWN", "nameserverNames": ["ns1.host.example", "ns2.host.example"]}}'`)
	b.mails("web,dns")
	zone := func(more string) map[string]string {
		return map[string]string{"dnszones/anna.example.db": "$TTL 14400\n@ 86400 IN SOA ns1.old.example. x.old.example. 1 3600 1800 1209600 86400\n@ IN NS ns1.old.example.\n@ IN A 192.0.2.7\nwww IN CNAME anna.example.\n" + more}
	}
	a := busy()
	a.Files = zone("blog IN A 198.51.100.1\n_x IN TXT \"one\"\n")
	b.old.accounts["anna"] = a
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}}); err != nil {
		t.Fatal(err)
	}
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3}
	b.steps(6)
	move := b.text(`SELECT id::text FROM moves`)
	const records = `SELECT string_agg(concat_ws(' ', r->>'name', r->>'type', r->>'data'), ', ' ORDER BY r->>'name' COLLATE "C", r->>'type', r->>'data') FROM zone_versions v JOIN zones z ON z.id = v.zone_id AND z.version = v.number, jsonb_array_elements(v.records) r`
	b.is("records", records, `_x TXT one, blog A 198.51.100.1`)

	// Somebody adds one here. Over there, one changes, one goes, and one is new that does
	// not go together with the one that was added here.
	b.exec(`UPDATE zone_versions SET records = records || '[{"name": "here", "type": "A", "ttl": 3600, "data": "203.0.113.7"}]'`)
	b.exec(`UPDATE sites SET php_version = '8.4' WHERE name = 'shop-anna-example'`)
	a.PHP, a.Suspended = "ea-php83", true
	a.Files = zone("blog IN A 198.51.100.2\nnew IN MX 10 mx.else.example.\nhere IN CNAME else.example.\n")
	b.old.accounts["anna"] = a
	got := b.fetched(s, id, move)
	slices.Sort(got)
	want := []string{
		"changed anna.example: It has PHP 8.3 now, instead of 8.2.",
		"changed anna.example: New records: 2. Taken out: 2. These could not be taken over: the CNAME record of here.anna.example: ",
		"changed suspended: The account was suspended there, and so is the project.",
	}
	if len(got) != len(want) || !slices.EqualFunc(got, want, strings.HasPrefix) {
		t.Errorf("%q", got)
	}
	b.is("records", records, `blog A 198.51.100.2, here A 203.0.113.7, new MX 10 mx.else.example.`)
	b.is("versions of PHP", `SELECT string_agg(php_version, ' ' ORDER BY name) FROM sites`, "8.3 8.4") // one was changed here, too
	b.is("suspended", `SELECT kind || ' ' || reason FROM suspensions`, "staff The account was suspended on the server that it comes from.")
	const password = `SELECT verifier FROM database_users WHERE name = 'anna_shop'`
	b.is("a password that cPanel has changed meanwhile", password, cpmovetest.HashMySQL("secret"))

	// It goes on there, and then is suspended here for another reason, which is ours.
	a.Suspended = false
	b.old.accounts["anna"] = a
	if got := b.fetched(s, id, move); !slices.Equal(got, []string{"changed suspended: The account goes on there, and so does the project."}) {
		t.Errorf("%q", got)
	}
	b.is("suspended", `SELECT count(*)::text FROM suspensions`, "0")
}

// An account that came suspended has none of its databases' passwords. They come once it goes on there.
func TestKeepUpAfterSuspension(t *testing.T) {
	a := busy()
	a.Suspended = true
	b, s, id := newOldBed(t, a)
	b.confirmed(s, id)
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3}
	move := b.here(s, id, "anna")[0]
	const password = `SELECT verifier FROM database_users WHERE name = 'anna_shop'`
	if got := b.text(password); got == cpmovetest.HashMySQL("secret") || got == "" {
		t.Errorf("at first: %q", got)
	}
	a.Suspended = false
	b.old.accounts["anna"] = a
	got := b.fetched(s, id, move)
	slices.Sort(got)
	if want := []string{"changed anna_shop: It has another password there, and has it here, too.", "changed suspended: The account goes on there, and so does the project."}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	b.is("then", password, cpmovetest.HashMySQL("secret"))
}
