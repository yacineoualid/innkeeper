// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// TestExampleFile keeps the documented example valid.
func TestExampleFile(t *testing.T) {
	data, err := os.ReadFile("../../packaging/install/setup.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseFile(data)
	if err != nil {
		t.Fatalf("ParseFile(example) = %v", err)
	}
	if _, err := clean(a); err != nil {
		t.Fatalf("the example's answers are not valid: %v", err)
	}
	if a.GetPurpose() != setupv1.Purpose_PURPOSE_OWN || a.GetIdentity().GetNameservers() != setupv1.Nameservers_NAMESERVERS_OWN ||
		a.GetBackups().GetS3().GetBucket() != "example-backups" || a.GetAi().GetProvider() != setupv1.AiProvider_AI_PROVIDER_ANTHROPIC ||
		len(a.GetRoles()) != 9 || a.GetRoles()[3] != nodev1.NodeRole_NODE_ROLE_MAIL_MX {
		t.Errorf("example = %v", a)
	}
}

func TestParseFile(t *testing.T) {
	a, err := ParseFile([]byte(`
purpose: COMMERCIAL
hostingModel: PURPOSE_SHARED_NOT_REALLY_but_ignored_below
`))
	if err == nil {
		t.Errorf("an enum value of another enum was accepted: %v", a)
	}

	a, err = ParseFile([]byte(`
language: en
purpose: commercial
hostingModel: HOSTING_MODEL_SHARED   # JSON name and full value
roles: [web, Mail-MX]
identity:
  hostname: host1.example.com
  nameservers: external
backups:
  target: remote
  remote: {host: b.example.com, port: 2222, user: backup, path: /srv}
business:
  tax_regime: eu-vat
  invoice_next_number: 1001
  brand_color: "#7a1f3d"
  address: |
    1 Road
    Town
ai:
  provider: openai-compatible
  base_url: ~
`))
	if err != nil {
		t.Fatal(err)
	}
	want := &setupv1.SetupAnswers{
		Language:     "en",
		Purpose:      setupv1.Purpose_PURPOSE_COMMERCIAL,
		HostingModel: setupv1.HostingModel_HOSTING_MODEL_SHARED,
		Roles:        []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_MAIL_MX},
		Identity:     &setupv1.ServerIdentity{Hostname: "host1.example.com", Nameservers: setupv1.Nameservers_NAMESERVERS_EXTERNAL},
		Backups: &setupv1.Backups{
			Target: setupv1.BackupTarget_BACKUP_TARGET_REMOTE,
			Remote: &setupv1.RemoteTarget{Host: "b.example.com", Port: 2222, User: "backup", Path: "/srv"},
		},
		Business: &setupv1.Business{
			TaxRegime: setupv1.TaxRegime_TAX_REGIME_EU_VAT, InvoiceNextNumber: 1001, BrandColor: "#7a1f3d", Address: "1 Road\nTown\n",
		},
		Ai: &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE},
	}
	if !proto.Equal(a, want) {
		t.Errorf("ParseFile =\n%v\nwant\n%v", a, want)
	}

	for _, data := range []string{"", "# nothing\n", "---\n", "~\n"} {
		if a, err := ParseFile([]byte(data)); err != nil || !proto.Equal(a, &setupv1.SetupAnswers{}) {
			t.Errorf("ParseFile(%q) = %v, %v", data, a, err)
		}
	}
}

func TestParseFileRefuses(t *testing.T) {
	tests := []struct {
		data, want string
	}{
		{"purpose: own\npurpos: own\n", "line 2: purpos: unknown field"},
		{"identity:\n  hostname: a.example.com\n  colour: red\n", "line 3: identity.colour: unknown field"},
		{"ai:\n  provider: anthropic\n  key: sk-1\n", "--ai-key-file"},
		{"backups:\n  s3:\n    secret_access_key: x\n", "--s3-secret-file"},
		{"done: [purpose]\n", "the wizard sets done itself"},
		{"purpose: own\npurpose: commercial\n", "given twice"},
		{"purpose: own\nPurpose: own\n", "unknown field"},
		{"purpose: maybe\n", `unknown value "maybe"; use one of own, commercial`},
		{"purpose: [own]\n", "expected a single value"},
		{"roles: web\n", "expected a list"},
		{"roles: [web, kitchen]\n", "roles[1]: unknown value"},
		{"identity: host1.example.com\n", "expected a mapping"},
		{"backups:\n  remote:\n    port: twenty-two\n", "expected a whole number"},
		{"backups:\n  remote:\n    port: -1\n", "expected a whole number"},
		{"- purpose\n", "expected a mapping"},
		{"purpose: own\n---\npurpose: own\n", "one YAML document"},
		{"x: &a [1]\nidentity: *a\n", "x: unknown field"},
		{"identity: &id {hostname: a.example.com}\nbackups: *id\n", "expected a mapping"},
		{"purpose: \"own\n", "yaml"},
		{strings.Repeat("#", maxFile+1), "larger than"},
	}
	for _, tt := range tests {
		_, err := ParseFile([]byte(tt.data))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("ParseFile(%q) = %v, want an error with %q", tt.data, err, tt.want)
		}
	}
}
