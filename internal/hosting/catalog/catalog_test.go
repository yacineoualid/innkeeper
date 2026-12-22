// SPDX-License-Identifier: AGPL-3.0-only

package catalog

import (
	"context"
	"maps"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	files "github.com/yacineoualid/innkeeper/catalog"
)

// TestBuiltIn reads the catalogue that comes with Innkeeper, so that an app
// that a server would refuse cannot be released.
func TestBuiltIn(t *testing.T) {
	c, err := Load(context.Background(), files.Files)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range c {
		names = append(names, a.ID)
		if strings.Contains(a.File, "SPDX") {
			t.Errorf("%s: the licence's line would be installed", a.ID)
		}
		// Docker Hub counts downloads by address (ADR-0026, decision 10).
		for _, line := range strings.Split(a.File, "\n") {
			if _, image, ok := strings.Cut(line, "image: "); ok && !strings.Contains(strings.Split(image, "/")[0], ".") {
				t.Errorf("%s: the image %s is from Docker Hub", a.ID, image)
			}
		}
		if len(a.Summary) > 80 || !strings.HasSuffix(a.Summary, ".") || a.Installer == "" && !strings.HasSuffix(a.Setup.Text, ".") {
			t.Errorf("%s: its summary or its setup is not a short sentence", a.ID)
		}
	}
	if got := strings.Join(names, " "); got != "ghost laravel umami uptime-kuma wordpress" {
		t.Errorf("apps %s", got)
	}
	if _, ok := c.Find("ghost"); !ok {
		t.Error("no ghost")
	}
	if _, ok := c.Find("n8n"); ok {
		t.Error("found an app that is not there")
	}
}

const (
	goodManifest = `# SPDX-License-Identifier: Apache-2.0
revision: 1
name: Shop
summary: A shop.
website: https://example.com
licence: MIT
memory_mib: 100
disk_mib: 200
serves: {service: web, port: 80}
setup: {path: /admin, text: Go there.}
variables:
  - {name: URL, from: url}
  - {name: DB_PASSWORD, from: password}
  - {name: KEY, from: hex-key}
`
	goodCompose = `# SPDX-License-Identifier: Apache-2.0
services:
  web:
    image: registry.example.com/shop:2
    environment: {URL: "${URL}", DB: "postgres://a:${DB_PASSWORD}@db", KEY: "${KEY}"}
    expose: ["80"]
`
)

func app(manifest, compose string) fstest.MapFS {
	return fstest.MapFS{"shop/manifest.yaml": {Data: []byte(manifest)}, "shop/compose.yaml": {Data: []byte(compose)}}
}

func TestLoad(t *testing.T) {
	c, err := Load(context.Background(), app(goodManifest, goodCompose))
	if err != nil {
		t.Fatal(err)
	}
	a := c[0]
	if a.ID != "shop" || a.Revision != 1 || !strings.HasPrefix(a.File, "services:") || !a.UsesURL() {
		t.Errorf("%+v", a)
	}
	for name, tc := range map[string]struct {
		in      fstest.MapFS
		problem string
	}{
		"nothing":            {fstest.MapFS{}, "is empty"},
		"no Compose file":    {fstest.MapFS{"shop/manifest.yaml": {Data: []byte(goodManifest)}}, "compose.yaml"},
		"a command":          {app(goodManifest+"run: rm -rf /\n", goodCompose), "field run not found"},
		"no revision":        {app(strings.Replace(goodManifest, "revision: 1", "revision: 0", 1), goodCompose), "no revision"},
		"no notes":           {app(strings.Replace(goodManifest, "revision: 1", "revision: 2", 1), goodCompose), "no notes"},
		"a plain website":    {app(strings.Replace(goodManifest, "https://example.com", "http://example.com", 1), goodCompose), "not an https address"},
		"another site":       {app(strings.Replace(goodManifest, "/admin", "//evil.example", 1), goodCompose), "is not a path"},
		"a script":           {app(strings.Replace(goodManifest, "/admin", "javascript:x", 1), goodCompose), "is not a path"},
		"an unknown source":  {app(strings.Replace(goodManifest, "from: url", "from: shell", 1), goodCompose), "none of password"},
		"a variable twice":   {app(goodManifest+"  - {name: KEY, from: hex-key}\n", goodCompose), "there twice"},
		"an unused variable": {app(goodManifest+"  - {name: MORE, from: hex-key}\n", goodCompose), "does not use the variable MORE"},
		"a missing variable": {app(goodManifest, goodCompose+"    command: \"${OTHER:-x}\"\n"), "where the variable OTHER is from"},
		"a refused key":      {app(goodManifest, goodCompose+"    privileged: true\n"), "privileged"},
		"no version":         {app(goodManifest, strings.Replace(goodCompose, "shop:2", "shop", 1)), "has no version"},
		"latest":             {app(goodManifest, strings.Replace(goodCompose, "shop:2", "shop:latest", 1)), "has no version"},
		"another port":       {app(strings.Replace(goodManifest, "port: 80", "port: 81", 1), goodCompose), "with the port 81"},
		"a secret elsewhere": {app(goodManifest, goodCompose+"    command: \"${KEY}\"\n"), "secret"},
	} {
		if _, err := Load(context.Background(), tc.in); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: %v, want %q", name, err, tc.problem)
		}
	}
}

func TestLoadInstaller(t *testing.T) {
	const good = `revision: 1
name: Press
summary: A site.
website: https://example.com
licence: MIT
memory_mib: 100
disk_mib: 100
installer: wordpress
languages:
  - {code: en_US, name: English}
  - {code: fr_FR, name: Français}
`
	load := func(manifest string, more fstest.MapFS) (Catalog, error) {
		files := fstest.MapFS{"press/manifest.yaml": {Data: []byte(manifest)}}
		maps.Copy(files, more)
		return Load(context.Background(), files)
	}
	c, err := load(good, nil)
	if err != nil || c[0].Installer != "wordpress" || len(c[0].Languages) != 2 || c[0].File != "" {
		t.Fatalf("%+v, %v", c, err)
	}
	for name, tc := range map[string]struct{ manifest, problem string }{
		"another installer": {strings.Replace(good, "installer: wordpress", "installer: shell", 1), "no agent has"},
		"a setup page":      {good + "setup: {path: /, text: Go.}\n", "has no serves, setup or variables"},
		"a language twice":  {good + "  - {code: fr_FR, name: Français}\n", "there twice"},
		"a bad language":    {good + "  - {code: --path=x, name: X}\n", "not valid"},
		"no languages":      {good[:strings.Index(good, "languages:")], "no languages"},
		"Laravel in French": {strings.Replace(good, "installer: wordpress", "installer: laravel", 1), "only WordPress has languages"},
	} {
		if _, err := load(tc.manifest, nil); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: %v, want %q", name, err, tc.problem)
		}
	}
	if _, err := load(good, fstest.MapFS{"press/compose.yaml": {Data: []byte("services: {}")}}); err == nil {
		t.Error("an installer and a Compose file")
	}
	if _, err := Load(context.Background(), app(goodManifest+"languages: [{code: fr_FR, name: Français}]\n", goodCompose)); err == nil {
		t.Error("a container app with languages")
	}
}

func TestImageTag(t *testing.T) {
	got := map[string]string{}
	want := map[string]string{
		"nginx": "", "nginx:1": "1", "r.example.com:5000/a/b": "", "r.example.com:5000/a/b:2-slim": "2-slim", "a/b:3@sha256:00": "3",
	}
	for image := range want {
		got[image] = imageTag(image)
	}
	if !maps.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestValues(t *testing.T) {
	c, err := Load(context.Background(), app(goodManifest, goodCompose))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for range 2 {
		for _, v := range c[0].Values("https://shop.example.com", nil) {
			switch v.GetName() {
			case "URL":
				if v.GetValue() != "https://shop.example.com" || v.GetSecret() {
					t.Errorf("URL: %v", v)
				}
				continue
			case "DB_PASSWORD":
				if !regexp.MustCompile(`^[A-Za-z0-9]{24}$`).MatchString(v.GetValue()) {
					t.Errorf("a password like %q", v.GetValue())
				}
			case "KEY":
				if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(v.GetValue()) {
					t.Errorf("a key like %q", v.GetValue())
				}
			}
			if !v.GetSecret() || seen[v.GetValue()] {
				t.Errorf("%s is no secret, or the same again", v.GetName())
			}
			seen[v.GetValue()] = true
		}
	}
	if got := c[0].Values("", func(name string) bool { return name != "KEY" }); len(got) != 1 || got[0].GetName() != "KEY" {
		t.Errorf("only what is missing: %v", got)
	}
}
