// SPDX-License-Identifier: AGPL-3.0-only

package openapi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/gen/openapi"
)

func document(t *testing.T) *Document {
	t.Helper()
	var d Document
	if err := json.Unmarshal(openapi.Document, &d); err != nil {
		t.Fatal(err)
	}
	return &d
}

// TestDocument looks at the whole document as others read it.
func TestDocument(t *testing.T) {
	d := document(t)
	ids := map[string]bool{}
	for path, verbs := range d.Paths {
		for verb, op := range verbs {
			at := verb + " " + path
			if ids[op.OperationID] || op.OperationID == "" {
				t.Errorf("%s has the ID %q, which another one has", at, op.OperationID)
			}
			ids[op.OperationID] = true
			if len(op.Summary) < 8 || !strings.Contains(op.Summary, " ") || strings.HasSuffix(op.Summary, ".") {
				t.Errorf("%s says %q", at, op.Summary)
			}
			for _, w := range []string{" them", " one ", " any,", "Is for", "Is about"} {
				if strings.Contains(op.Summary+" ", w+" ") && !strings.Contains(op.Summary, "one of") && len(op.Summary) < 30 {
					t.Errorf("%s says %q, and nobody knows of what", at, op.Summary)
				}
			}
			for _, p := range op.Parameters {
				if p.In == "path" != strings.Contains(path, "{"+p.Name+"}") {
					t.Errorf("%s has %s in its %s", at, p.Name, p.In)
				}
			}
		}
	}
	text := string(openapi.Document)
	for _, bad := range []string{"ADR-", "TODO", "InvalidArgument", "innkeeper.v1", "project_id"} {
		if strings.Contains(text, bad) {
			t.Errorf("it has %q", bad)
		}
	}
	// All that is referred to is there, and nothing that nobody refers to.
	for name := range d.Components.Schemas {
		if !strings.Contains(text, `"#/components/schemas/`+name+`"`) {
			t.Errorf("nobody needs %s", name)
		}
	}
	for _, part := range strings.Split(text, `"#/components/schemas/`)[1:] {
		if name, _, _ := strings.Cut(part, `"`); d.Components.Schemas[name] == nil {
			t.Errorf("there is no %s", name)
		}
	}
}

func TestSplit(t *testing.T) {
	for words, want := range map[string][2]string{
		"ListSites returns the sites. More of it.":    {"Returns the sites", "More of it."},
		"ListSites returns PHP 8.3 and others.\nMore": {"Returns PHP 8.3 and others", "More"},
		"":                  {"ListSites", ""},
		"ListSites goes on": {"Goes on", ""},
	} {
		if s, r := split("ListSites", words); s != want[0] || r != want[1] {
			t.Errorf("%q: %q, %q", words, s, r)
		}
	}
}

// TestGone breaks the document in all ways that programs would notice.
func TestGone(t *testing.T) {
	gone := func(change func(d *Document)) string {
		t.Helper()
		d := document(t)
		change(d)
		b, err := d.Encode()
		if err != nil {
			t.Fatal(err)
		}
		g, err := Gone(openapi.Document, b)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(g, "; ")
	}
	sites, record := "/projects/{projectId}/sites", "/zones/{zoneId}/records"
	for want, change := range map[string]func(d *Document){
		"": func(d *Document) {
			d.Paths["/new"] = map[string]*Operation{"get": d.Paths[sites]["get"]}
			d.Components.Schemas["Site"].Properties["new"] = &Schema{Type: "string"}
			d.Components.Schemas["SiteKind"].Enum = append(d.Components.Schemas["SiteKind"].Enum, "SITE_KIND_NEW")
			d.Paths[sites]["get"].Summary = "Something else"
			d.Paths[sites]["get"].Parameters = append(d.Paths[sites]["get"].Parameters, Parameter{Name: "new", In: "query", Schema: &Schema{Type: "string"}})
		},
		"GET " + sites + " is gone":         func(d *Document) { delete(d.Paths[sites], "get") },
		"Site.phpVersion is gone":           func(d *Document) { delete(d.Components.Schemas["Site"].Properties, "phpVersion") },
		"Site.phpVersion is something else": func(d *Document) { d.Components.Schemas["Site"].Properties["phpVersion"].Type = "integer" },
		"SiteKind has no SITE_KIND_APP any more": func(d *Document) {
			s := d.Components.Schemas["SiteKind"]
			s.Enum = slices.DeleteFunc(s.Enum, func(v string) bool { return v == "SITE_KIND_APP" })
		},
		"GET " + sites + " needs all for sites now, and not see for sites": func(d *Document) { d.Paths[sites]["get"].Needs.Level = "all" },
		"GET " + sites + " is not for programs of a project any more":      func(d *Document) { d.Paths[sites]["get"].Needs.For = []string{"host", "reseller", "customer"} },
		"DELETE " + record + " has no data in its query any more": func(d *Document) {
			o := d.Paths[record]["delete"]
			o.Parameters = slices.DeleteFunc(o.Parameters, func(p Parameter) bool { return p.Name == "data" })
		},
		"POST " + record + ", the body is gone": func(d *Document) { d.Paths[record]["post"].RequestBody = nil },
	} {
		if got := gone(change); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
