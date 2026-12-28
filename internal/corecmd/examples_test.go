// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// example runs one of the programs in examples/, as somebody does who copied it.
func example(t *testing.T, ts *httptest.Server, key string, env []string, args ...string) (string, error) {
	t.Helper()
	for _, tool := range []string{"bash", "curl", "jq", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is not here", tool)
			}
			t.Skipf("%s is not here", tool)
		}
	}
	trust := filepath.Join(t.TempDir(), "trust.pem")
	if err := os.WriteFile(trust, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "../../examples/programs/"+args[0], args[1:]...) //nolint:gosec // ours
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "CURL_CA_BUNDLE=" + trust, "SSL_CERT_FILE=" + trust, "INNKEEPER_URL=" + ts.URL + "/", "INNKEEPER_KEY=" + key}, env...)
	out, err := c.CombinedOutput()
	return string(out), err
}

// TestCertificateExample proves a domain with a record, against the whole control plane.
func TestCertificateExample(t *testing.T) {
	h, annas, berts, _ := newHotel(t)
	h.program("anna", "certs", auth.Change, map[string]string{"customerId": annas[optionsv1.Names_NAMES_CUSTOMER], "projectId": annas[optionsv1.Names_NAMES_PROJECT]})
	// A name server that has everything at once.
	h.one(`WITH n AS (UPDATE nodes SET roles = '{control,web,dns}' RETURNING id)
		INSERT INTO node_objects (node_id, kind, object_id, generation, observed_generation, state, spec, revision) SELECT n.id, 'zone', $1, 1000, 1000, 'ready', '', 1 FROM n RETURNING node_id`, annas[optionsv1.Names_NAMES_ZONE])
	name := func(th things) (name string) {
		if err := h.st.Pool().QueryRow(t.Context(), "SELECT name FROM zones WHERE id = $1", th[optionsv1.Names_NAMES_ZONE]).Scan(&name); err != nil {
			t.Fatal(err)
		}
		return name
	}
	records := func() string { return h.path("certs", "GET", "/zones/"+annas[optionsv1.Names_NAMES_ZONE], "").body }
	for _, domain := range []string{name(annas), "www." + name(annas)} {
		env := []string{"CERTBOT_DOMAIN=" + domain, "CERTBOT_VALIDATION=a+word/with=signs&more"}
		if out, err := example(t, h.ts, h.keys["certs"], env, "certificate.sh", "add"); err != nil || out != "" {
			t.Fatalf("add for %s: %v, %s", domain, err, out)
		}
		want := `"name":"` + strings.TrimSuffix("_acme-challenge."+domain, "."+name(annas)) + `","type":"TXT","ttl":60,"data":"a+word/with=signs\u0026more"`
		if got := strings.ReplaceAll(records(), "&", `\u0026`); !strings.Contains(got, want) {
			t.Errorf("no record for %s in %s", domain, got)
		}
		if out, err := example(t, h.ts, h.keys["certs"], env, "certificate.sh", "remove"); err != nil || out != "" {
			t.Fatalf("remove for %s: %v, %s", domain, err, out)
		}
		if strings.Contains(records(), "a+word") {
			t.Errorf("the record for %s is still there", domain)
		}
	}
	// Somebody else's domain.
	out, err := example(t, h.ts, h.keys["certs"], []string{"CERTBOT_DOMAIN=" + name(berts), "CERTBOT_VALIDATION=x"}, "certificate.sh", "add")
	if err == nil || !strings.Contains(out, "this program sees no domain that has "+name(berts)) {
		t.Errorf("somebody else's: %v, %s", err, out)
	}
	out, err = example(t, h.ts, "ikp_nothing", []string{"CERTBOT_DOMAIN=" + name(annas), "CERTBOT_VALIDATION=x"}, "certificate.sh", "add")
	if err == nil || !strings.Contains(out, "GET /projects: this key is not good") {
		t.Errorf("with a bad key: %v, %s", err, out)
	}
}

// TestNewVersionExample runs an app's build. No server is connected here, so the made-up one of the
// test says what comes back.
func TestNewVersionExample(t *testing.T) {
	h, annas, _, _ := newHotel(t)
	h.program("anna", "ci", auth.Change, map[string]string{"customerId": annas[optionsv1.Names_NAMES_CUSTOMER], "projectId": annas[optionsv1.Names_NAMES_PROJECT]})
	out, err := example(t, h.ts, h.keys["ci"], nil, "new-version.sh", "nothing")
	if err == nil || !strings.Contains(out, "there is no app nothing") {
		t.Errorf("no such app: %v, %s", err, out)
	}
	keys := map[string]bool{}
	for state, want := range map[string]string{"SUCCEEDED": "the new version is online", "FAILED": "the build failed: FAILED"} {
		builds, looks, asked := 0, 0, map[string]bool{}
		made := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			said := `{"code":"not_found","message":"no such path"}`
			switch r.Method + " " + r.URL.Path {
			case "GET /api/v1/projects":
				said = `{"accounts":[{"id":"p1","name":"shop"}]}`
			case "GET /api/v1/projects/p1/apps":
				said = `{"processes":[{"id":"a0","name":"worker"},{"id":"a1","name":"web"}]}`
			case "POST /api/v1/apps/a1/build":
				if key := r.Header.Get("Idempotency-Key"); !asked[key] {
					asked[key], keys[key] = true, true
					builds++
					w.WriteHeader(http.StatusServiceUnavailable) // it began, and nobody hears of it
				}
				said = `{}`
			case "GET /api/v1/apps/a1/build":
				said = `{"build":{"id":"b0","state":"PROCESS_RUN_STATE_SUCCEEDED"},"lines":[]}`
				if builds > 0 {
					looks++
				}
				if looks > 1 { // the server has begun
					said = `{"build":{"id":"b1","state":"PROCESS_RUN_STATE_` + state + `"},"lines":[{"text":"npm ci"},{"text":"done, \"all\" of it"}]}`
				}
			}
			_, _ = w.Write([]byte(said))
		}))
		out, err := example(t, made, "k", nil, "new-version.sh", "web")
		made.Close()
		if (err == nil) != (state == "SUCCEEDED") || builds != 1 || looks != 2 || !strings.Contains(out, "npm ci\ndone, \"all\" of it\n"+want) {
			t.Errorf("%s: %d builds, %d looks, %v, %s", state, builds, looks, err, out)
		}
	}
	if len(keys) != 2 {
		t.Errorf("two builds with the keys %v", keys)
	}
}

// TestBillsExample writes a month's bills, of answers that are made of the contract.
func TestBillsExample(t *testing.T) {
	h, _, _, _ := newHotel(t)
	h.program("olive", "books", auth.See, nil)
	const head = "number,date,kind,customer,currency,net,tax,gross,owed\n"
	if out, err := example(t, h.ts, h.keys["books"], nil, "bills.py", "2027-01"); err == nil || !strings.Contains(out, "/bills: nothing is sold here") {
		t.Errorf("where nothing is sold: %v, %s", err, out)
	}
	money := func(currency string, decimals uint32, units int64) *salesv1.Money {
		return &salesv1.Money{Currency: currency, Units: units, Decimals: &decimals}
	}
	euros := func(units int64) *salesv1.Money { return money("EUR", 2, units) }
	bill := func(id, number, day, customer string, kind billingv1.InvoiceKind, net, tax, owed int64) *billingv1.Invoice {
		i := &billingv1.Invoice{Id: id, Number: number, CustomerName: customer, Kind: kind, Net: euros(net), Tax: euros(tax), Gross: euros(net + tax), Owed: euros(owed)}
		if day != "" {
			at, err := time.Parse(time.DateOnly, day)
			if err != nil {
				t.Fatal(err)
			}
			i.IssuedOn = timestamppb.New(at)
		}
		return i
	}
	const invoice, credit = billingv1.InvoiceKind_INVOICE_KIND_INVOICE, billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE
	yen := bill("6", "2027-2", "2027-01-31", `Kaffee, "schwarz"`, invoice, 0, 0, 0)
	yen.Net, yen.Tax, yen.Gross, yen.Owed = money("JPY", 0, 1000), money("JPY", 0, 100), money("JPY", 0, 1100), money("JPY", 0, 0)
	pages := map[string]*billingv1.ListAllInvoicesResponse{
		"":  {More: true, Invoices: []*billingv1.Invoice{bill("9", "", "", "Tulips", invoice, 5, 0, 5), bill("8", "2027-3", "2027-02-01", "Tulips", invoice, 1000, 190, 0)}},
		"8": {More: true, Invoices: []*billingv1.Invoice{yen, bill("5", "G-1", "2027-01-05", "=1+1", credit, 5, 1, 0)}},
		"5": {More: true, Invoices: []*billingv1.Invoice{bill("4", "2027-1", "2027-01-01", "Tulips", invoice, 1234567, 234568, 1469135), bill("3", "2026-9", "2026-12-31", "Tulips", invoice, 1000, 190, 0)}},
	}
	tooMany := true
	made := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/bills" || r.Header.Get("Authorization") != "Bearer k" || pages[r.URL.Query().Get("after")] == nil {
			t.Errorf("it asks for %s", r.URL)
		}
		if tooMany {
			tooMany = false
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "too many requests"})
			return
		}
		b, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(pages[r.URL.Query().Get("after")])
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(b)
	}))
	defer made.Close()
	want := head + `2027-2,2027-01-31,bill,"Kaffee, ""schwarz""",JPY,1000,100,1100,0
G-1,2027-01-05,credit note,'=1+1,EUR,-0.05,-0.01,-0.06,0.00
2027-1,2027-01-01,bill,Tulips,EUR,12345.67,2345.68,14691.35,14691.35
`
	if out, err := example(t, made, "k", nil, "bills.py", "2027-01"); err != nil || out != want {
		t.Errorf("January: %v\n%s\nwant\n%s", err, out, want)
	}
}
