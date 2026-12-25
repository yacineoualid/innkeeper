// SPDX-License-Identifier: AGPL-3.0-only

// Package catalog reads the app catalogue that comes with Innkeeper
// (ADR-0027, decision 1): what each app is, and the Compose file that is
// installed. The files are in the folder catalog/ of the repository.
package catalog

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/compose"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

// App is an app of the catalogue: its manifest.
type App struct {
	// ID is the name of the app's folder.
	ID string `yaml:"-"`
	// File is the Compose file; "" for an app with an Installer.
	File string `yaml:"-"`
	// Installer names what installs the app into a site, in the agent, such
	// as installation.WordPress; "" for a container app.
	Installer string `yaml:"installer"`
	// Languages are those that WordPress can be installed in, its default
	// first.
	Languages []Language `yaml:"languages"`

	// Revision goes up with every change to the file, and Notes say what
	// changed.
	Revision  uint32     `yaml:"revision"`
	Notes     string     `yaml:"notes"`
	Name      string     `yaml:"name"`
	Summary   string     `yaml:"summary"`
	Website   string     `yaml:"website"`
	Licence   string     `yaml:"licence"`
	MemoryMiB uint32     `yaml:"memory_mib"`
	DiskMiB   uint32     `yaml:"disk_mib"`
	Serves    Serves     `yaml:"serves"`
	Setup     Setup      `yaml:"setup"`
	Variables []Variable `yaml:"variables"`
}

// Language is a language of an app: its code, as the app names it, and its
// name in the language itself.
type Language struct {
	Code string `yaml:"code"`
	Name string `yaml:"name"`
}

// Serves is the service, and its port, that the app's site leads to.
type Serves struct {
	Service string `yaml:"service"`
	Port    uint32 `yaml:"port"`
}

// Setup is the page to open once the app is installed, and what to do there.
type Setup struct {
	Path string `yaml:"path"`
	Text string `yaml:"text"`
}

// Variable is a variable of the Compose file, and where its value is from.
type Variable struct {
	Name string `yaml:"name"`
	From Source `yaml:"from"`
}

// Source is where a variable's value is from.
type Source string

const (
	// Password is 24 random letters and digits, kept as a secret. They need
	// no quotes in a URL or a shell, where Compose files put them.
	Password Source = "password"
	// HexKey is 64 random hexadecimal digits, kept as a secret.
	HexKey Source = "hex-key"
	// URL is the address of the app's site.
	URL Source = "url"
)

// Catalog is the apps, by name.
type Catalog []App

// Find returns the app with an ID.
func (c Catalog) Find(id string) (App, bool) {
	i := slices.IndexFunc(c, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, false
	}
	return c[i], true
}

// Load reads and checks every app's folder.
func Load(ctx context.Context, files fs.FS) (Catalog, error) {
	manifests, err := fs.Glob(files, "*/manifest.yaml")
	if err != nil {
		return nil, err
	}
	if len(manifests) == 0 {
		return nil, errors.New("the app catalogue is empty")
	}
	var c Catalog
	for _, m := range manifests {
		a, err := load(ctx, files, path.Dir(m))
		if err != nil {
			return nil, fmt.Errorf("the catalogue's app %s: %w", path.Dir(m), err)
		}
		c = append(c, a)
	}
	slices.SortFunc(c, func(a, b App) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return c, nil
}

func load(ctx context.Context, files fs.FS, dir string) (App, error) {
	a := App{ID: dir}
	manifest, err := fs.ReadFile(files, dir+"/manifest.yaml")
	if err != nil {
		return a, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(manifest))
	dec.KnownFields(true)
	if err := dec.Decode(&a); err != nil {
		return a, err
	}
	file, err := fs.ReadFile(files, dir+"/compose.yaml")
	if a.Installer != "" {
		if !errors.Is(err, fs.ErrNotExist) {
			return a, errors.New("it has an installer, so it has no Compose file")
		}
		return a, a.check(ctx)
	}
	if err != nil {
		return a, err
	}
	a.File = withoutHeader(string(file))
	return a, a.check(ctx)
}

// withoutHeader leaves out the licence's line, which is the catalogue's and
// not the installed app's.
func withoutHeader(file string) string {
	first, rest, _ := strings.Cut(file, "\n")
	if strings.HasPrefix(first, "# SPDX-License-Identifier:") {
		return rest
	}
	return file
}

func (a App) check(ctx context.Context) error {
	if err := process.CheckName(a.ID); err != nil {
		return fmt.Errorf("its folder: %w", err)
	}
	for what, missing := range map[string]bool{
		"revision": a.Revision == 0, "name": a.Name == "", "summary": a.Summary == "", "licence": a.Licence == "",
		"memory_mib": a.MemoryMiB == 0, "disk_mib": a.DiskMiB == 0, "setup": a.Setup.Text == "" && a.Installer == "",
		"notes": a.Revision > 1 && a.Notes == "",
	} {
		if missing {
			return errors.New("the manifest has no " + what)
		}
	}
	if u, err := url.Parse(a.Website); err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("the website %q is not an https address", a.Website)
	}
	if a.Installer != "" {
		return a.checkInstaller()
	}
	if len(a.Languages) > 0 {
		return errors.New("only an app with an installer has languages")
	}
	if u, err := url.Parse(a.Setup.Path); err != nil || !strings.HasPrefix(a.Setup.Path, "/") || strings.HasPrefix(a.Setup.Path, "//") || u.Host != "" {
		return fmt.Errorf("the setup path %q is not a path", a.Setup.Path)
	}
	settings, sealed := map[string]string{}, map[string]*agentv1.SealedValue{}
	for _, v := range a.Variables {
		if err := container.CheckVariable(v.Name, "x", false); err != nil {
			return err
		}
		if _, again := settings[v.Name]; again || sealed[v.Name] != nil {
			return fmt.Errorf("the variable %s is there twice", v.Name)
		}
		switch v.From {
		case Password, HexKey:
			sealed[v.Name] = &agentv1.SealedValue{}
		case URL:
			settings[v.Name] = "https://app.example.com"
		default:
			return fmt.Errorf("the variable %s is from %q, which is none of password, hex-key and url", v.Name, v.From)
		}
	}
	r := compose.Read(ctx, compose.Input{File: a.File, Settings: settings, Secrets: sealed})
	if refused := r.Refused(); len(refused) > 0 {
		return errors.New("the Compose file: " + compose.Describe(refused[0]))
	}
	used := map[string]bool{}
	for _, v := range r.Variables {
		used[v.GetName()] = true
		if _, ok := settings[v.GetName()]; !ok && sealed[v.GetName()] == nil {
			return fmt.Errorf("the manifest does not say where the variable %s is from", v.GetName())
		}
	}
	for _, v := range a.Variables {
		if !used[v.Name] {
			return fmt.Errorf("the Compose file does not use the variable %s", v.Name)
		}
	}
	return a.checkServices(r.Services)
}

// checkInstaller checks an app that the agent installs into a site.
func (a App) checkInstaller() error {
	if a.Installer != installation.WordPress && a.Installer != installation.Laravel {
		return fmt.Errorf("no agent has the installer %q", a.Installer)
	}
	if a.Serves != (Serves{}) || a.Setup != (Setup{}) || len(a.Variables) > 0 {
		return errors.New("an app with an installer has no serves, setup or variables")
	}
	if a.Installer == installation.Laravel {
		if len(a.Languages) > 0 {
			return errors.New("only WordPress has languages")
		}
		return nil
	}
	seen := map[string]bool{}
	for _, l := range a.Languages {
		if installation.CheckLanguage(l.Code) != nil || l.Name == "" || seen[l.Code] {
			return fmt.Errorf("the language %q is not valid, has no name or is there twice", l.Code)
		}
		seen[l.Code] = true
	}
	if len(seen) == 0 {
		return errors.New("the manifest has no languages")
	}
	return nil
}

func (a App) checkServices(services []*agentv1.ContainerServiceSpec) error {
	serves := false
	for _, s := range services {
		// Update images would jump to the next major version, whatever it
		// asks of the app's data.
		if tag := imageTag(s.GetImage()); tag == "" || tag == "latest" {
			return fmt.Errorf("the image %s of the service %s has no version", s.GetImage(), s.GetName())
		}
		for _, p := range s.GetPorts() {
			serves = serves || s.GetName() == a.Serves.Service && p.GetContainerPort() == a.Serves.Port
		}
	}
	if !serves {
		return fmt.Errorf("the Compose file has no service %s with the port %d", a.Serves.Service, a.Serves.Port)
	}
	return nil
}

var tagged = regexp.MustCompile(`^[^@]*/?[^/:@]+:([^/:@]+)(@.*)?$`)

func imageTag(image string) string {
	m := tagged.FindStringSubmatch(image)
	if m == nil {
		return ""
	}
	return m[1]
}

// Digest is a Compose file's, to see later whether it was changed.
func Digest(file string) []byte {
	d := sha256.Sum256([]byte(file))
	return d[:]
}

// Values are the app's variables with new values, but for those that exist
// already. address is the site's.
func (a App) Values(address string, exists func(name string) bool) []*hostingv1.VariableInput {
	var out []*hostingv1.VariableInput
	for _, v := range a.Variables {
		if exists != nil && exists(v.Name) {
			continue
		}
		in := &hostingv1.VariableInput{Name: v.Name, Secret: v.From != URL}
		switch v.From {
		case URL:
			in.Value = address
		case HexKey:
			b := make([]byte, 32)
			_, _ = rand.Read(b) // never fails
			in.Value = hex.EncodeToString(b)
		case Password:
			in.Value = database.GeneratePassword()
		}
		out = append(out, in)
	}
	return out
}

// UsesURL reports whether the app must know its site's address.
func (a App) UsesURL() bool {
	return slices.ContainsFunc(a.Variables, func(v Variable) bool { return v.From == URL })
}
