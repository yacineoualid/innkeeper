// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

func TestProfiles(t *testing.T) {
	own, com := setupv1.Purpose_PURPOSE_OWN, setupv1.Purpose_PURPOSE_COMMERCIAL
	single, shared := setupv1.HostingModel_HOSTING_MODEL_SINGLE, setupv1.HostingModel_HOSTING_MODEL_SHARED
	tests := []struct {
		purpose  setupv1.Purpose
		model    setupv1.HostingModel
		want     setupv1.Profile
		id       string
		features []string
	}{
		{own, single, setupv1.Profile_PROFILE_PERSONAL_SERVER, "personal_server", []string{}},
		{own, shared, setupv1.Profile_PROFILE_PERSONAL_SHARED, "personal_shared", []string{"support", "customers", "multi_server"}},
		{com, single, setupv1.Profile_PROFILE_COMMERCIAL_SINGLE, "commercial_single", []string{"commerce", "support", "customers", "resellers"}},
		{
			com, shared, setupv1.Profile_PROFILE_COMMERCIAL_SHARED, "commercial_shared",
			[]string{"commerce", "support", "customers", "multi_server", "resellers"},
		},
		{own, setupv1.HostingModel_HOSTING_MODEL_UNSPECIFIED, setupv1.Profile_PROFILE_UNSPECIFIED, "", []string{}},
		{setupv1.Purpose_PURPOSE_UNSPECIFIED, shared, setupv1.Profile_PROFILE_UNSPECIFIED, "", []string{}},
	}
	for _, tt := range tests {
		p := ProfileOf(tt.purpose, tt.model)
		if p != tt.want || profileID(p) != tt.id || parseProfile(tt.id) != p || !slices.Equal(Features(p), tt.features) {
			t.Errorf("ProfileOf(%v, %v) = %v %q %v", tt.purpose, tt.model, p, profileID(p), Features(p))
		}
	}
	// Features returns a copy.
	f := Features(setupv1.Profile_PROFILE_COMMERCIAL_SHARED)
	f[0] = "changed"
	if Features(setupv1.Profile_PROFILE_COMMERCIAL_SHARED)[0] != FeatureCommerce {
		t.Error("Features returned the internal slice")
	}
}

func TestClean(t *testing.T) {
	a, err := clean(&setupv1.SetupAnswers{
		Roles: []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_EDGE, nodev1.NodeRole_NODE_ROLE_WEB},
		Done:  []setupv1.SetupStep{setupv1.SetupStep_SETUP_STEP_AI, setupv1.SetupStep_SETUP_STEP_PURPOSE, setupv1.SetupStep_SETUP_STEP_AI},
		Identity: &setupv1.ServerIdentity{
			Hostname:        " Host1.Example.COM. ",
			PublicIpv4:      " 192.0.2.10",
			PublicIpv6:      "2001:DB8::10",
			PanelDomain:     "panel.example.com",
			Nameservers:     setupv1.Nameservers_NAMESERVERS_OWN,
			NameserverNames: []string{"NS1.example.com", "ns1.example.com.", "", "ns2.example.com"},
			AcmeEmail:       " admin@example.com ",
		},
		Backups: &setupv1.Backups{
			Target: setupv1.BackupTarget_BACKUP_TARGET_S3,
			S3:     &setupv1.S3Target{Endpoint: "https://s3.example.com/", Bucket: "my.bucket", AccessKeyId: " AKIA "},
		},
		Business: &setupv1.Business{Country: "fr", Currency: "eur", TaxId: "fr 123", BrandColor: "#7A1F3D", Address: "1 Road\r\nTown "},
		Ai:       &setupv1.AISettings{BaseUrl: "http://localhost:11434/v1/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := &setupv1.SetupAnswers{
		Language: "en",
		Roles:    []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_CONTROL, nodev1.NodeRole_NODE_ROLE_EDGE, nodev1.NodeRole_NODE_ROLE_WEB},
		Done:     []setupv1.SetupStep{setupv1.SetupStep_SETUP_STEP_PURPOSE, setupv1.SetupStep_SETUP_STEP_AI},
		Identity: &setupv1.ServerIdentity{
			Hostname:        "host1.example.com",
			PublicIpv4:      "192.0.2.10",
			PublicIpv6:      "2001:db8::10",
			Nameservers:     setupv1.Nameservers_NAMESERVERS_OWN,
			NameserverNames: []string{"ns1.example.com", "ns2.example.com"},
			AcmeEmail:       "admin@example.com",
		},
		Backups: &setupv1.Backups{
			Target: setupv1.BackupTarget_BACKUP_TARGET_S3,
			S3:     &setupv1.S3Target{Endpoint: "https://s3.example.com", Bucket: "my.bucket", AccessKeyId: "AKIA"},
		},
		Business: &setupv1.Business{Country: "FR", Currency: "EUR", TaxId: "FR 123", BrandColor: "#7a1f3d", Address: "1 Road\nTown"},
		Ai:       &setupv1.AISettings{BaseUrl: "http://localhost:11434/v1"},
	}
	if !proto.Equal(a, want) {
		t.Errorf("clean =\n%v\nwant\n%v", a, want)
	}

	// No roles is no answer; external nameservers need no names.
	a, err = clean(&setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{
		Nameservers: setupv1.Nameservers_NAMESERVERS_EXTERNAL, NameserverNames: []string{"ns1.example.com"},
	}})
	if err != nil || len(a.GetRoles()) != 0 || len(a.GetIdentity().GetNameserverNames()) != 0 {
		t.Errorf("clean = %v, %v", a, err)
	}
	if _, err := clean(nil); err != nil {
		t.Errorf("clean(nil) = %v", err)
	}
}

func TestCleanRefuses(t *testing.T) {
	tests := []struct {
		path string
		a    *setupv1.SetupAnswers
	}{
		{"language", &setupv1.SetupAnswers{Language: "fr"}},
		{"purpose", &setupv1.SetupAnswers{Purpose: 9}},
		{"roles", &setupv1.SetupAnswers{Roles: []nodev1.NodeRole{99}}},
		{"done", &setupv1.SetupAnswers{Done: []setupv1.SetupStep{setupv1.SetupStep_SETUP_STEP_UNSPECIFIED}}},
		{"identity.hostname", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{Hostname: "localhost"}}},
		{"identity.hostname", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{Hostname: "192.0.2.1"}}},
		{"identity.hostname", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{Hostname: "-bad.example.com"}}},
		{"identity.hostname", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{Hostname: "under_score.example.com"}}},
		{"identity.public_ipv4", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{PublicIpv4: "2001:db8::1"}}},
		{"identity.public_ipv4", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{PublicIpv4: "127.0.0.1"}}},
		{"identity.public_ipv6", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{PublicIpv6: "192.0.2.1"}}},
		{"identity.public_ipv6", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{PublicIpv6: "fe80::1"}}},
		{"identity.nameserver_names", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{
			Nameservers: setupv1.Nameservers_NAMESERVERS_OWN, NameserverNames: []string{"ns1"},
		}}},
		{"identity.acme_email", &setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{AcmeEmail: "Admin <a@example.com>"}}},
		{"backups.local_path", &setupv1.SetupAnswers{Backups: &setupv1.Backups{LocalPath: "backups"}}},
		{"backups.local_path", &setupv1.SetupAnswers{Backups: &setupv1.Backups{LocalPath: "/"}}},
		{"backups.local_path", &setupv1.SetupAnswers{Backups: &setupv1.Backups{LocalPath: "/var/../etc"}}},
		{"backups.s3.endpoint", &setupv1.SetupAnswers{Backups: &setupv1.Backups{S3: &setupv1.S3Target{Endpoint: "http://s3.example.com"}}}},
		{"backups.s3.endpoint", &setupv1.SetupAnswers{Backups: &setupv1.Backups{S3: &setupv1.S3Target{Endpoint: "https://u:p@s3.example.com"}}}},
		{"backups.s3.bucket", &setupv1.SetupAnswers{Backups: &setupv1.Backups{S3: &setupv1.S3Target{Bucket: "No"}}}},
		{"backups.s3.access_key_id", &setupv1.SetupAnswers{Backups: &setupv1.Backups{S3: &setupv1.S3Target{AccessKeyId: "a b"}}}},
		{"backups.remote.port", &setupv1.SetupAnswers{Backups: &setupv1.Backups{Remote: &setupv1.RemoteTarget{Port: 70000}}}},
		{"backups.remote.user", &setupv1.SetupAnswers{Backups: &setupv1.Backups{Remote: &setupv1.RemoteTarget{User: "Root!"}}}},
		{"backups.remote.host", &setupv1.SetupAnswers{Backups: &setupv1.Backups{Remote: &setupv1.RemoteTarget{Host: "bad host"}}}},
		{"business.legal_name", &setupv1.SetupAnswers{Business: &setupv1.Business{LegalName: strings.Repeat("x", 201)}}},
		{"business.legal_name", &setupv1.SetupAnswers{Business: &setupv1.Business{LegalName: "Line\nbreak"}}},
		{"business.country", &setupv1.SetupAnswers{Business: &setupv1.Business{Country: "FRA"}}},
		{"business.currency", &setupv1.SetupAnswers{Business: &setupv1.Business{Currency: "E"}}},
		{"business.invoice_prefix", &setupv1.SetupAnswers{Business: &setupv1.Business{InvoicePrefix: "INV #"}}},
		{"business.brand_color", &setupv1.SetupAnswers{Business: &setupv1.Business{BrandColor: "red"}}},
		{"business.tax_regime", &setupv1.SetupAnswers{Business: &setupv1.Business{TaxRegime: 7}}},
		{"ai.base_url", &setupv1.SetupAnswers{Ai: &setupv1.AISettings{BaseUrl: "ftp://example.com"}}},
		{"ai.provider", &setupv1.SetupAnswers{Ai: &setupv1.AISettings{Provider: 42}}},
	}
	for _, tt := range tests {
		_, err := clean(tt.a)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Path != tt.path {
			t.Errorf("clean(%v) = %v, want an error on %s", tt.a, err, tt.path)
			continue
		}
		if !strings.Contains(fe.ForPeople(), ": ") || fe.ForPeople() == fe.Message {
			t.Errorf("%s has no label: %q", tt.path, fe.ForPeople())
		}
	}
}

func TestCleanSecret(t *testing.T) {
	if v, err := cleanSecret("ai_key", "  sk-123\n"); err != nil || v != "sk-123" {
		t.Errorf("cleanSecret = %q, %v", v, err)
	}
	for _, bad := range []string{"a\nb", strings.Repeat("k", maxSecret+1), "bad\x00"} {
		if _, err := cleanSecret("ai_key", bad); err == nil {
			t.Errorf("cleanSecret(%q) accepted", bad)
		}
	}
}

// complete returns answers that need nothing more for a personal server.
func complete() *setupv1.SetupAnswers {
	return &setupv1.SetupAnswers{
		Language:     "en",
		Purpose:      setupv1.Purpose_PURPOSE_OWN,
		HostingModel: setupv1.HostingModel_HOSTING_MODEL_SINGLE,
		Identity: &setupv1.ServerIdentity{
			Hostname: "host1.example.com", PublicIpv4: "192.0.2.10",
			Nameservers: setupv1.Nameservers_NAMESERVERS_EXTERNAL, AcmeEmail: "admin@example.com",
		},
		Backups: &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_NONE},
		Ai:      &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_NONE},
	}
}

func TestIssues(t *testing.T) {
	none := &setupv1.SecretsSet{}
	if got := issues(complete(), none); len(got) != 0 {
		t.Fatalf("issues of complete answers = %v", got)
	}
	if got := issues(&setupv1.SetupAnswers{}, none); len(got) < 5 {
		t.Errorf("issues of empty answers = %v", got)
	}

	steps := func(a *setupv1.SetupAnswers, set *setupv1.SecretsSet) []setupv1.SetupStep {
		var out []setupv1.SetupStep
		for _, i := range issues(a, set) {
			if i.GetMessage() == "" {
				t.Errorf("issue without a message: %v", i)
			}
			out = append(out, i.GetStep())
		}
		return out
	}
	const (
		identity = setupv1.SetupStep_SETUP_STEP_IDENTITY
		backups  = setupv1.SetupStep_SETUP_STEP_BACKUPS
		business = setupv1.SetupStep_SETUP_STEP_BUSINESS
	)
	tests := []struct {
		name   string
		change func(a *setupv1.SetupAnswers)
		set    *setupv1.SecretsSet
		want   []setupv1.SetupStep
	}{
		{"own nameservers", func(a *setupv1.SetupAnswers) {
			a.Identity.Nameservers = setupv1.Nameservers_NAMESERVERS_OWN
			a.Identity.NameserverNames = []string{"ns1.example.com"}
		}, none, []setupv1.SetupStep{identity}},
		{"no address", func(a *setupv1.SetupAnswers) { a.Identity.PublicIpv4 = "" }, none, []setupv1.SetupStep{identity}},
		{"IPv6 only", func(a *setupv1.SetupAnswers) { a.Identity.PublicIpv4, a.Identity.PublicIpv6 = "", "2001:db8::1" }, none, nil},
		{"S3 without its secret", func(a *setupv1.SetupAnswers) {
			a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{
				Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyId: "k",
			}}
		}, none, []setupv1.SetupStep{backups}},
		{"S3 with its secret", func(a *setupv1.SetupAnswers) {
			a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{
				Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyId: "k",
			}}
		}, &setupv1.SecretsSet{S3SecretKey: true}, nil},
		{"local without a path", func(a *setupv1.SetupAnswers) {
			a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL}
		}, none, []setupv1.SetupStep{backups}},
		{"another server, which is not offered", func(a *setupv1.SetupAnswers) {
			a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_REMOTE, Remote: &setupv1.RemoteTarget{
				Host: "b.example.com", User: "backup", Path: "/srv",
			}}
		}, none, []setupv1.SetupStep{backups}},
		{"who sells is said later", func(a *setupv1.SetupAnswers) {
			a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
			a.Business = &setupv1.Business{InvoicePrefix: "INV-", InvoiceNextNumber: 1}
		}, none, nil},
		{"who sells is half said", func(a *setupv1.SetupAnswers) {
			a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
			a.Business = &setupv1.Business{LegalName: "Host"}
		}, none, []setupv1.SetupStep{business, business, business}},
		{"EU VAT outside the EU", func(a *setupv1.SetupAnswers) {
			a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
			a.Business = &setupv1.Business{
				LegalName: "Host", Address: "1 Road", Country: "US", Currency: "USD", TaxRegime: setupv1.TaxRegime_TAX_REGIME_EU_VAT,
			}
		}, none, []setupv1.SetupStep{business}},
		{"EU VAT in France", func(a *setupv1.SetupAnswers) {
			a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
			a.Business = &setupv1.Business{
				LegalName: "Host", Address: "1 Road", Country: "FR", Currency: "EUR", TaxRegime: setupv1.TaxRegime_TAX_REGIME_EU_VAT,
			}
		}, none, nil},
		{"AI without a key", func(a *setupv1.SetupAnswers) {
			a.Ai.Provider = setupv1.AiProvider_AI_PROVIDER_ANTHROPIC
		}, none, nil},
		{"AI with a key", func(a *setupv1.SetupAnswers) {
			a.Ai.Provider = setupv1.AiProvider_AI_PROVIDER_MISTRAL
		}, &setupv1.SecretsSet{AiKey: true}, nil},
		{"compatible without a URL", func(a *setupv1.SetupAnswers) {
			a.Ai.Provider = setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE
		}, none, nil},
		{"nobody was asked about AI", func(a *setupv1.SetupAnswers) { a.Ai = nil }, none, nil},
		{"compatible without a key", func(a *setupv1.SetupAnswers) {
			a.Ai = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "http://localhost:11434/v1"}
		}, none, nil},
	}
	for _, tt := range tests {
		a := complete()
		tt.change(a)
		if got := steps(a, tt.set); !slices.Equal(got, tt.want) {
			t.Errorf("%s: issues in steps %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestCompleteSteps(t *testing.T) {
	a := complete()
	all := []setupv1.SetupStep{
		setupv1.SetupStep_SETUP_STEP_PURPOSE, setupv1.SetupStep_SETUP_STEP_HOSTING_MODEL, setupv1.SetupStep_SETUP_STEP_ROLES,
		setupv1.SetupStep_SETUP_STEP_IDENTITY, setupv1.SetupStep_SETUP_STEP_EMAIL, setupv1.SetupStep_SETUP_STEP_BACKUPS,
		setupv1.SetupStep_SETUP_STEP_AI,
	}
	if got := completeSteps(a, &setupv1.SecretsSet{}); !slices.Equal(got, all) {
		t.Errorf("completeSteps = %v", got)
	}
	a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
	a.Identity.PublicIpv4 = ""
	got := completeSteps(a, &setupv1.SecretsSet{})
	if slices.Contains(got, setupv1.SetupStep_SETUP_STEP_BUSINESS) || slices.Contains(got, setupv1.SetupStep_SETUP_STEP_IDENTITY) ||
		!slices.Contains(got, setupv1.SetupStep_SETUP_STEP_PURPOSE) {
		t.Errorf("completeSteps of incomplete commercial answers = %v", got)
	}
	if !slices.Contains(stepsOf(a), setupv1.SetupStep_SETUP_STEP_BUSINESS) {
		t.Error("a commercial service has no business step")
	}
}

func TestChangedAreas(t *testing.T) {
	a, b := complete(), complete()
	if got := changedAreas(a, b); len(got) != 0 {
		t.Errorf("changedAreas of equal answers = %v", got)
	}
	b.Identity.Hostname = "host2.example.com"
	b.Done = []setupv1.SetupStep{setupv1.SetupStep_SETUP_STEP_IDENTITY}
	if got := changedAreas(a, b); !slices.Equal(got, []string{"identity", "done"}) {
		t.Errorf("changedAreas = %v", got)
	}
}
