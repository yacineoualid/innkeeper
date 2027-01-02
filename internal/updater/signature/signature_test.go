// SPDX-License-Identifier: AGPL-3.0-only

package signature

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/yacineoualid/innkeeper/internal/updater/signature/signaturetest"
)

var sums = []byte("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  innkeeper_0.2.0_amd64.deb\n")

func authority(t *testing.T) (*signaturetest.Authority, []Keys) {
	t.Helper()
	a, err := signaturetest.New()
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.Keys()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return a, Given(file)
}

func sign(t *testing.T, a *signaturetest.Authority, who, issuer string, data []byte) []byte {
	t.Helper()
	b, err := a.Sign(who, issuer, data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheck(t *testing.T) {
	a, keys := authority(t)
	other, otherKeys := authority(t)
	const issuer = signaturetest.Issuer
	release := sign(t, a, signaturetest.Workflow("v0.2.0"), issuer, sums)
	pre := sign(t, a, signaturetest.Workflow("v0.2.0-alpha.1"), issuer, sums)
	for _, tt := range []struct {
		name    string
		sums    []byte
		bundle  []byte
		version string
		keys    []Keys
		want    string // part of the error; empty for none
	}{
		{"a release", sums, release, "0.2.0", keys, ""},
		{"any release", sums, release, "", keys, ""},
		{"a pre-release", sums, pre, "0.2.0-alpha.1", keys, ""},
		{"any release, which is a pre-release", sums, pre, "", keys, ""},
		{"with the second keys", sums, release, "0.2.0", append(otherKeys, keys...), ""},

		{"other files", append([]byte("0"), sums[1:]...), release, "0.2.0", keys, "invalid signature"},
		{"another version", sums, release, "0.2.1", keys, "no matching"},
		{"a pre-release of it", sums, pre, "0.2.0", keys, "no matching"},
		{"a dot is a dot", sums, sign(t, a, signaturetest.Workflow("v0x2.0"), issuer, sums), "0.2.0", keys, "no matching"},
		{"a longer tag", sums, sign(t, a, signaturetest.Workflow("v0.2.0/x"), issuer, sums), "", keys, "no matching"},
		{"another authority", sums, sign(t, other, signaturetest.Workflow("v0.2.0"), issuer, sums), "0.2.0", keys, "keys.json"},
		{"another repository", sums, sign(t, a, strings.Replace(signaturetest.Workflow("v0.2.0"), "yacineoualid", "somebody", 1), issuer, sums), "0.2.0", keys, "no matching"},
		{"another workflow", sums, sign(t, a, strings.Replace(signaturetest.Workflow("v0.2.0"), "release.yml", "ci.yml", 1), issuer, sums), "0.2.0", keys, "no matching"},
		{"a branch", sums, sign(t, a, strings.Replace(signaturetest.Workflow("v0.2.0"), "/tags/", "/heads/", 1), issuer, sums), "0.2.0", keys, "no matching"},
		{"a person", sums, sign(t, a, "mailto:somebody@example.com", "https://accounts.example.com", sums), "", keys, "no matching"},
		{"not vouched for by GitHub", sums, sign(t, a, signaturetest.Workflow("v0.2.0"), "https://accounts.example.com", sums), "0.2.0", keys, "no matching"},
		{"not a version", sums, release, "0.2.0|.*", keys, "is not a version"},
		{"no signature", sums, []byte("not found"), "0.2.0", keys, "cannot be read"},
		{"no keys", sums, release, "0.2.0", Given("/nowhere"), "no such file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(tt.sums, tt.bundle, tt.version, tt.keys)
			switch {
			case tt.want == "" && err != nil:
				t.Fatal(err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// Each proof that is taken away or changed makes the signature worthless.
func TestCheckWantsEveryProof(t *testing.T) {
	a, keys := authority(t)
	good := sign(t, a, signaturetest.Workflow("v0.2.0"), signaturetest.Issuer, sums)
	entry := func(b map[string]any) map[string]any {
		return b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)
	}
	for name, change := range map[string]func(b map[string]any){
		"not in the log": func(b map[string]any) {
			b["verificationMaterial"].(map[string]any)["tlogEntries"] = []any{}
		},
		"without the log's word":  func(b map[string]any) { delete(entry(b), "inclusionPromise") },
		"without a place in it":   func(b map[string]any) { delete(entry(b), "inclusionProof") },
		"signed at another time":  func(b map[string]any) { entry(b)["integratedTime"] = "1700000000" },
		"another place in it":     func(b map[string]any) { entry(b)["logIndex"] = "7" },
		"another signature in it": func(b map[string]any) { b["messageSignature"].(map[string]any)["signature"] = "MEUCIQ==" },
	} {
		t.Run(name, func(t *testing.T) {
			var b map[string]any
			if err := json.Unmarshal(good, &b); err != nil {
				t.Fatal(err)
			}
			change(b)
			changed, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			if err := Check(sums, changed, "0.2.0", keys); err == nil {
				t.Fatal("it is taken for good")
			}
		})
	}
}

// The keys that are built in are Sigstore's, and are read as such.
func TestBuiltInKeys(t *testing.T) {
	m, err := Sigstore(t.TempDir())[0].load()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.FulcioCertificateAuthorities()) == 0 || len(m.CTLogs()) == 0 || len(m.RekorLogs()) == 0 {
		t.Fatal("the built-in keys are not complete")
	}
	if !bytes.Contains(builtIn, []byte("https://rekor.sigstore.dev")) {
		t.Fatal("the built-in keys are not Sigstore's")
	}
	var none *root.TrustedRoot
	if m, err := material(none, os.ErrNotExist); err == nil || m != nil {
		t.Fatal("no keys are taken for some")
	}
}

// TestCheckHoles has the list of known holes signed by others, among them the same workflow on a branch.
func TestCheckHoles(t *testing.T) {
	a, keys := authority(t)
	other, _ := authority(t)
	const issuer = signaturetest.Issuer
	list := []byte("a list")
	good := sign(t, a, signaturetest.Lister, issuer, list)
	if err := CheckHoles(list, good, keys); err != nil {
		t.Errorf("the list: %v", err)
	}
	for name, c := range map[string]struct {
		list, bundle []byte
	}{
		"another list":             {[]byte("a 1ist"), good},
		"no signature":             {list, nil},
		"another authority":        {list, sign(t, other, signaturetest.Lister, issuer, list)},
		"the workflow on a branch": {list, sign(t, a, strings.Replace(signaturetest.Lister, "heads/main", "heads/claude/x", 1), issuer, list)},
		"on a longer branch":       {list, sign(t, a, signaturetest.Lister+"-2", issuer, list)},
		"the release workflow":     {list, sign(t, a, signaturetest.Workflow("v0.2.0"), issuer, list)},
		"another repository":       {list, sign(t, a, strings.Replace(signaturetest.Lister, "yacineoualid", "somebody", 1), issuer, list)},
		"another issuer":           {list, sign(t, a, signaturetest.Lister, "https://evil.example", list)},
	} {
		if err := CheckHoles(c.list, c.bundle, keys); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	if err := Check(list, good, "", keys); err == nil {
		t.Error("who makes the list can release")
	}
}
