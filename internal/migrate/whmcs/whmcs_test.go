// SPDX-License-Identifier: AGPL-3.0-only

package whmcs_test

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/form"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

var today = time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)

func host(seed int64, clients int) *whmcstest.Host {
	return whmcstest.MakeUp(rand.New(rand.NewSource(seed)), "8.13.1", today, clients) //nolint:gosec // made-up names
}

func dump(t testing.TB, h *whmcstest.Host, kind whmcstest.Kind) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := h.Write(&b, kind); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// rows keeps everything that a dump has.
type rows map[string][]map[string]whmcs.Value

func (r rows) Table(t *whmcs.Table) error { r[t.Name] = nil; return nil }

func (r rows) Row(t *whmcs.Table, values []whmcs.Value) error {
	m := map[string]whmcs.Value{}
	for i, c := range t.Columns {
		m[c.Name] = values[i]
	}
	r[t.Name] = append(r[t.Name], m)
	return nil
}

func TestReadDump(t *testing.T) {
	h := host(1, 40)
	for _, kind := range []whmcstest.Kind{whmcstest.MySQLDump, whmcstest.PHPMyAdmin, whmcstest.OneByOne} {
		got := rows{}
		if err := whmcs.ReadDump(bytes.NewReader(dump(t, h, kind)), got); err != nil {
			t.Fatalf("kind %d: %v", kind, err)
		}
		if len(got["tblclients"]) != len(h.Clients) || len(got["tblinvoices"]) != len(h.Invoices) || len(got["tblhosting"]) != len(h.Services) {
			t.Fatalf("kind %d: %d clients, %d invoices, %d services", kind, len(got["tblclients"]), len(got["tblinvoices"]), len(got["tblhosting"]))
		}
		for i, c := range h.Clients {
			if g := got["tblclients"][i]; g["email"].Text != c.Email || g["notes"].Text != c.Notes || g["companyname"].Text != c.Company {
				t.Errorf("kind %d: client %d is %v", kind, i, g)
			}
		}
		for i, x := range h.Tickets {
			if g := got["tbltickets"][i]; g["message"].Text != x.Text {
				t.Errorf("kind %d: a ticket says %q, not %q", kind, g["message"].Text, x.Text)
			}
		}
		if g := got["tblinvoices"][0]["paymethodid"]; !g.Null {
			t.Errorf("kind %d: NULL is %+v", kind, g)
		}
	}
}

// TestReadDumpOddities has what other programs write.
func TestReadDumpOddities(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"CREATE TABLE a (b int);INSERT INTO a VALUES(1),(-2),(.5);", "1|-2|.5"},
		{"create table if not exists `a` (`b` text comment 'x,)\\'y', key (`b`(10)), unique key `z` (b)); insert ignore into `a` values ('it''s'),('\\'');", "it's|'"},
		{"CREATE TABLE a (b blob);\nINSERT INTO a VALUES (0x4142),(X'4344'),(_binary 'x\\0y');", "AB|CD|x\x00y"},
		{"CREATE TABLE a (b text);\n-- a; remark'\n# another'\n/* and ' one */INSERT INTO a (b) VALUES ('\\\\'),('a\\\\'), ( 'c' ) ;", `\|a\|c`},
		{"CREATE TABLE a (b text);INSERT INTO a VALUES ('x') ON DUPLICATE KEY UPDATE b=VALUES(b);INSERT INTO a VALUES ('y')", "x|y"},
		{"CREATE TABLE a (b text);INSERT INTO other VALUES (1,2);LOCK TABLES a WRITE;INSERT INTO a VALUES ('" + strings.Repeat("long ", 200_000) + "');", strings.Repeat("long ", 200_000)},
		{"CREATE VIEW v AS SELECT 1; CREATE TABLE a (b text);DELIMITER //\nCREATE TRIGGER x BEGIN INSERT INTO a VALUES (';'); END//\nDELIMITER ;\nINSERT INTO a VALUES ('z');", "z"},
	} {
		got := rows{}
		if err := whmcs.ReadDump(strings.NewReader(c.in), got); err != nil {
			t.Errorf("%.80s: %v", c.in, err)
			continue
		}
		var all []string
		for _, r := range got["a"] {
			all = append(all, r["b"].Text)
		}
		if s := strings.Join(all, "|"); s != c.want {
			t.Errorf("%.80s: %.80q, not %.80q", c.in, s, c.want)
		}
	}
	for _, in := range []string{
		"", "hello", "SELECT 1;", "CREATE TABLE a (b text);INSERT INTO a VALUES ('x", "CREATE TABLE a (b text);INSERT INTO a VALUES (1,2);",
		"CREATE TABLE a (b text);INSERT INTO a VALUES (SLEEP(5));", "CREATE TABLE a (b text", "CREATE TABLE a (b text);INSERT INTO a VALUES x;",
	} {
		if err := whmcs.ReadDump(strings.NewReader(in), rows{}); !errors.Is(err, whmcs.ErrFormat) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func report(t testing.TB, h *whmcstest.Host, kind whmcstest.Kind) string {
	t.Helper()
	f := whmcs.NewForm()
	if err := whmcs.ReadDump(bytes.NewReader(dump(t, h, kind)), f); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := f.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestFormShows(t *testing.T) {
	for _, kind := range []whmcstest.Kind{whmcstest.MySQLDump, whmcstest.PHPMyAdmin} {
		got := report(t, host(2, 300), kind)
		for _, want := range []string{
			"tblclients: 100 to 1,000 rows\n",
			"    password, text: hash, bcrypt 2y (all)\n",
			"    status, enum: Active (most), Closed (",
			"    credit, decimal: number with 2 decimals (all)\n",
			"    paymethodid, int, or NULL: NULL (all)\n",
			"    firstname, text: word of up to 8 letters (all)\n",
			"    billingcycle, text: ",
			"    Version: version 8.13.1, and more\n",
			"    TaxType: Exclusive\n",
			", and 1 of others.\n",
			"the total of an invoice is its subtotal and taxes, less the credit: all\n",
			"the subtotal of an invoice is the sum of its lines: all\n",
			"the sum of its lines has the taxes in it: none\n",
			"a paid invoice has payments for exactly its total: all\n",
			"the credit of a client is the sum of the log: all\n",
			"the client of a service is there: all\n",
			"the product of a service is there: all\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("kind %d: no %q", kind, want)
			}
		}
		if t.Failed() {
			t.Log(got)
			return
		}
	}
}

var nameParts = regexp.MustCompile(`[A-Za-z0-9]{4,}`)

func TestFormGivesNobodyAway(t *testing.T) {
	// Words of WHMCS's that are also in names here, or that say nothing.
	fine := map[string]bool{"small": true, "large": true, "reseller": true, "care": true, "call": true, "first": true, "gmbh": true, "back": true, "gone": true, "where": true, "password": true, "host": true, "example": true, "hosting": true, "made": true, "live": true, "discover": true}
	for seed := range int64(6) {
		h := host(100+seed, 120)
		h.Clients[3].First = "Discover" // a word of our list
		got := report(t, h, whmcstest.MySQLDump)
		low := strings.ToLower(got)
		for _, n := range h.Names() {
			for _, p := range nameParts.FindAllString(n, -1) {
				if p = strings.ToLower(p); !fine[p] && !form.Known(p) && strings.Contains(low, p) {
					t.Errorf("the report has %q", p)
				}
			}
		}
		_, clients, _ := strings.Cut(got, "    firstname")
		if line, _, _ := strings.Cut(clients, "\n"); strings.Contains(line, "Discover") {
			t.Errorf("a first name is spelled out: %s", line)
		}
		if t.Failed() {
			t.Log(got)
			return
		}
	}
}

func TestOpen(t *testing.T) {
	text := []byte("CREATE TABLE a (b int);INSERT INTO a VALUES (7);")
	var gz, z bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write(text)
	_ = w.Close()
	zw := zip.NewWriter(&z)
	for _, n := range []string{"readme.txt", "whmcs_backup.sql"} {
		e, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = e.Write(text)
	}
	_ = zw.Close()
	dir := t.TempDir()
	for name, b := range map[string][]byte{"a.sql": text, "a.sql.gz": gz.Bytes(), "a.zip": z.Bytes()} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := whmcs.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		got := rows{}
		err = whmcs.ReadDump(r, got)
		if err := errors.Join(err, r.Close()); err != nil || len(got["a"]) != 1 {
			t.Errorf("%s: %v, %d rows", name, err, len(got["a"]))
		}
	}
}

// TestDamaged damages dumps by chance: reading must end soon, without a panic.
func TestDamaged(t *testing.T) {
	h := host(7, 12)
	r := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // chance, not a secret
	whole := dump(t, h, whmcstest.MySQLDump)
	for range 150 {
		b := bytes.Clone(whole)
		for range 1 + r.Intn(6) {
			i := r.Intn(len(b))
			if r.Intn(2) == 0 {
				b[i] = "'\\`(),;\"-/*0N"[r.Intn(13)]
			} else {
				copy(b[i:min(len(b), i+1+r.Intn(300))], b[r.Intn(len(b)):])
			}
		}
		start := time.Now()
		f := whmcs.NewForm()
		_ = whmcs.ReadDump(bytes.NewReader(b), f)
		if err := f.Write(io.Discard); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("a damaged dump took %v", d)
		}
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]whmcs.Amount{"12.34": 123400, "-0.05": -500, "7": 70000, "1.5000": 15000, "0.00": 0} {
		if got, ok := whmcs.ParseAmount(in); !ok || got != want {
			t.Errorf("%q is %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "x", "1.23456", "1,50", "--5", "99999999999999.00"} {
		if got, ok := whmcs.ParseAmount(in); ok {
			t.Errorf("%q is read as %d", in, got)
		}
	}
}
