// SPDX-License-Identifier: AGPL-3.0-only

// Package compose reads Compose files for container apps (ADR-0026). It
// turns the part of the format that Innkeeper runs into a plain list of
// services for the agent, and says of the rest what has no effect and what
// is refused. A key that it does not know is refused.
//
// It reads text that people paste, with the Compose project's own library:
// it opens no file, and the work it does for a file is bounded.
package compose

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/distribution/reference"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

const (
	noEffect = hostingv1.ComposeFindingKind_COMPOSE_FINDING_KIND_NO_EFFECT
	refused  = hostingv1.ComposeFindingKind_COMPOSE_FINDING_KIND_REFUSED
)

// fileName is how the library's messages name the file.
const fileName = "compose.yaml"

// Input is a Compose file and the variables it is filled with.
type Input struct {
	File string
	// Settings are the values that are not secret.
	Settings map[string]string
	// Secrets are the sealed ones. Their values are not needed: each goes as
	// it is into the environment that uses it.
	Secrets map[string]*agentv1.SealedValue
}

// Reading is what a Compose file says.
type Reading struct {
	// Services are what the server runs, by name; their ports have no port
	// of the server's yet.
	Services []*agentv1.ContainerServiceSpec
	// Volumes are the named volumes that the services use.
	Volumes  []string
	Findings []*hostingv1.ComposeFinding
	// Variables are those the file uses, by name.
	Variables []*hostingv1.ComposeVariable
}

// Refused returns the findings that keep the file from being used.
func (r *Reading) Refused() []*hostingv1.ComposeFinding {
	var out []*hostingv1.ComposeFinding
	for _, f := range r.Findings {
		if f.GetKind() == refused {
			out = append(out, f)
		}
	}
	return out
}

// Read reads a Compose file. What is wrong with it is in the findings: the
// file can be used only if none is refused.
func Read(ctx context.Context, in Input) *Reading {
	r := &reader{in: in, out: &Reading{}, vars: map[string]*hostingv1.ComposeVariable{}, missing: map[string]string{}}
	r.read(ctx)
	for _, name := range slices.Sorted(maps.Keys(r.vars)) {
		r.out.Variables = append(r.out.Variables, r.vars[name])
	}
	for _, name := range slices.Sorted(maps.Keys(r.missing)) {
		msg := "the file needs a value for the variable " + name
		if m := r.missing[name]; m != "" {
			msg += ": " + m
		}
		r.refuse("", "", msg)
	}
	// Refusals first; within a kind, by service and key.
	slices.SortStableFunc(r.out.Findings, func(a, b *hostingv1.ComposeFinding) int {
		return cmp.Or(-cmp.Compare(a.GetKind(), b.GetKind()), cmp.Compare(a.GetService(), b.GetService()), cmp.Compare(a.GetKey(), b.GetKey()))
	})
	if len(r.out.Refused()) > 0 {
		// Enough to show the services; no server gets half a file.
		for i, s := range r.out.Services {
			r.out.Services[i] = &agentv1.ContainerServiceSpec{Name: s.GetName(), Image: r.unmark(s.GetImage()), Ports: s.GetPorts()}
		}
		r.out.Volumes = nil
	}
	return r.out
}

type reader struct {
	in  Input
	out *Reading
	// vars are the variables seen so far, and missing those that the file
	// needs and that have no value, with the file's message.
	vars    map[string]*hostingv1.ComposeVariable
	missing map[string]string
	// marks stand for the secrets while the library fills in the variables:
	// each is a text that cannot be in the file.
	marks  map[string]string // by secret
	byMark map[string]string // by mark
	markRE *regexp.Regexp
	budget budget
	// services are the names of the file's services.
	services []string
}

func (r *reader) find(kind hostingv1.ComposeFindingKind, service, key, msg string) {
	f := &hostingv1.ComposeFinding{Kind: kind, Service: service, Key: key, Message: r.unmark(msg)}
	for _, g := range r.out.Findings {
		if proto.Equal(f, g) {
			return
		}
	}
	r.out.Findings = append(r.out.Findings, f)
}

func (r *reader) refuse(service, key, msg string) { r.find(refused, service, key, msg) }

func (r *reader) ignore(service, key, msg string) { r.find(noEffect, service, key, msg) }

func (r *reader) read(ctx context.Context) {
	switch {
	case strings.TrimSpace(r.in.File) == "":
		r.refuse("", "", "the file is empty")
		return
	case len(r.in.File) > container.MaxFile:
		r.refuse("", "", "the file is larger than 256 KiB")
		return
	case !utf8.ValidString(r.in.File) || strings.ContainsRune(r.in.File, 0):
		r.refuse("", "", "the file is not text in UTF-8")
		return
	}
	if err := r.mark(); err != nil {
		// Without random bytes, nothing works.
		slog.ErrorContext(ctx, "could not make marks for secrets", "error", err)
		r.refuse("", "", "the file could not be read; try again")
		return
	}
	// The library's own limits do not cover everything it does with a file.
	if msg := r.measure(); msg != "" {
		r.refuse("", "", msg)
		return
	}
	details := types.ConfigDetails{
		WorkingDir:  "/",
		ConfigFiles: []types.ConfigFile{{Filename: fileName, Content: []byte(r.in.File)}},
		Environment: types.Mapping{},
	}
	dict, err := loader.LoadModelWithContext(ctx, details, r.options)
	if r.budget.spent() {
		r.refuse("", "", "the file is too large once its variables are filled in")
		return
	}
	if err != nil {
		r.explain(err)
		return
	}
	// Before the library adds keys of its own.
	r.checkTop(dict)
	r.checkServices(dict)
	r.checkSecrets(dict, nil)
	project, err := loader.ModelToProject(dict, loader.ToOptions(&details, []func(*loader.Options){r.options}), details)
	if err != nil {
		r.explain(err)
		return
	}
	r.translate(project)
}

// options are the library's. Everything that would open another file is
// off, and so is what adds to the file; the checks are this package's own.
func (r *reader) options(o *loader.Options) {
	o.SetProjectName("app", true)
	o.SkipInclude, o.SkipExtends = true, true
	o.SkipResolveEnvironment, o.SkipResolveLabels = true, true
	o.ResolvePaths = false
	o.SkipNormalization, o.SkipConsistencyCheck, o.SkipDefaultValues = true, true, true
	o.MaxNodeVisits = 2 * maxNodes
	o.Interpolate.Substitute = r.substitute
	o.Interpolate.LookupValue = func(string) (string, bool) { return "", false } // substitute looks up itself
}

// mark makes the marks that stand for the secrets.
func (r *reader) mark() error {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	prefix := "innkeeper-secret-" + hex.EncodeToString(b) + "-"
	r.marks, r.byMark = map[string]string{}, map[string]string{}
	for i, name := range slices.Sorted(maps.Keys(r.in.Secrets)) {
		m := prefix + strconv.Itoa(i) + "."
		r.marks[name], r.byMark[m] = m, name
	}
	r.markRE = regexp.MustCompile(prefix + `[0-9]+\.`)
	return nil
}

// unmark writes the secrets' names in place of their marks.
func (r *reader) unmark(s string) string {
	if r.markRE == nil {
		return s
	}
	return r.markRE.ReplaceAllStringFunc(s, func(m string) string { return "${" + r.byMark[m] + "}" })
}

func (r *reader) marked(s string) bool { return r.markRE.MatchString(s) }

// value returns a variable's value, or a secret's mark.
func (r *reader) value(name string) (string, bool) {
	if m, ok := r.marks[name]; ok {
		return m, true
	}
	v, ok := r.in.Settings[name]
	return v, ok
}

// uses records that the file uses a variable.
func (r *reader) uses(name, defaultValue string, required bool) {
	v := r.vars[name]
	if v == nil {
		_, set := r.value(name)
		_, secret := r.marks[name]
		v = &hostingv1.ComposeVariable{Name: name, Set: set, Secret: secret}
		r.vars[name] = v
	}
	v.Required = v.Required || required
	if v.DefaultValue == "" {
		v.DefaultValue = defaultValue
	}
}

// substitute fills in a text's variables, within the budget.
func (r *reader) substitute(text string, _ template.Mapping) (string, error) {
	if !strings.Contains(text, "$") {
		return text, nil
	}
	if !r.budget.substitution(text) {
		return "", nil
	}
	needed := map[string]bool{}
	for name, v := range template.ExtractVariables(map[string]any{"": text}, nil) {
		r.uses(name, v.DefaultValue, v.Required)
		needed[name] = v.Required
	}
	return template.SubstituteWithOptions(text, func(name string) (string, bool) {
		v, ok := r.value(name)
		if (!ok || v == "") && needed[name] {
			// Said once for the variable; the rest of the file is read with
			// a value that fits most places.
			r.missing[name] = cmp.Or(r.missing[name], requiredMessage(text, name))
			return "1", true
		}
		if !r.budget.filled(len(v)) {
			return "", false
		}
		return v, ok
	}, template.WithoutLogging)
}

// requiredMessage is the file's own message for a variable without a value,
// as in ${NAME:?message}.
func requiredMessage(text, name string) string {
	for _, op := range []string{":?", "?"} {
		if _, rest, ok := strings.Cut(text, "${"+name+op); ok {
			msg, _, _ := strings.Cut(rest, "}")
			return strings.TrimSpace(msg)
		}
	}
	return ""
}

// parts splits a filled-in text of an environment into what is plain and
// the secrets in it.
func (r *reader) parts(s string) []*agentv1.SealedValue {
	var out []*agentv1.SealedValue
	for s != "" {
		at := r.markRE.FindStringIndex(s)
		if at == nil {
			return append(out, &agentv1.SealedValue{Value: s})
		}
		if at[0] > 0 {
			out = append(out, &agentv1.SealedValue{Value: s[:at[0]]})
		}
		secret := r.in.Secrets[r.byMark[s[at[0]:at[1]]]]
		if secret == nil {
			secret = &agentv1.SealedValue{}
		}
		out = append(out, proto.CloneOf(secret))
		s = s[at[1]:]
	}
	return out
}

// checkSecrets refuses a secret anywhere but in a value of a service's
// environment. Extensions (x-) are only read where the file uses them, and
// a service with profiles does not run.
func (r *reader) checkSecrets(v any, path []string) {
	inEnvironment := len(path) >= 3 && path[0] == "services" && path[2] == "environment"
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if strings.HasPrefix(k, "x-") || (len(path) == 1 && path[0] == "services" && leftOut(v[k])) {
				continue
			}
			if r.marked(k) {
				r.misplaced(path, k)
				continue
			}
			r.checkSecrets(v[k], append(slices.Clip(path), k))
		}
	case []any:
		for _, e := range v {
			r.checkSecrets(e, append(slices.Clip(path), ""))
		}
	case string:
		if inEnvironment && len(path) == 4 {
			// In a list, "NAME=value": the name is not a place for one.
			if path[3] != "" {
				return
			}
			v, _, _ = strings.Cut(v, "=")
		}
		if r.marked(v) {
			r.misplaced(path, v)
		}
	}
}

// misplaced refuses the secrets in a text at a path.
func (r *reader) misplaced(path []string, text string) {
	service, key := "", ""
	if len(path) >= 2 && path[0] == "services" {
		service, path = path[1], path[2:]
	}
	if len(path) > 0 {
		key = path[0]
	}
	for _, m := range r.markRE.FindAllString(text, -1) {
		name := r.byMark[m]
		msg := "the secret " + name + " can only be used in a service's environment"
		switch key {
		case "command", "entrypoint", "healthcheck":
			msg += ". Put it there; then, in a command that a shell runs, $$" + name + " reads it from the environment"
		}
		r.refuse(service, key, msg)
	}
}

// explain turns the library's errors into refusals.
func (r *reader) explain(err error) {
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		for _, e := range joined.Unwrap() {
			r.explain(e)
		}
		return
	}
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "validating "+fileName+": ")
	msg = strings.TrimPrefix(msg, "failed to parse "+fileName+": ")
	msg = strings.TrimPrefix(msg, "decoding failed due to the following error(s):\n\n")
	msg = strings.TrimPrefix(msg, "error while interpolating ")
	if text, ok := strings.CutPrefix(msg, "invalid interpolation format for "); ok {
		path, _, _ := strings.Cut(text, ".\n")
		service, key := r.place(path)
		r.refuse(service, key, "a $ here starts no variable: write ${NAME}, or $$ for a $")
		return
	}
	for line := range strings.Lines(msg) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		service, key := "", ""
		if at := pathRE.FindStringIndex(line); at != nil {
			service, key = r.place(strings.Trim(line[at[0]:at[1]], "':"))
			if at[0] == 0 {
				line = strings.TrimSpace(line[at[1]:])
			}
		}
		switch {
		case line == "false schema":
			line = "Compose has no such key"
		case strings.HasPrefix(line, "additional properties "):
			line = "Compose has no such key: " + strings.TrimSuffix(strings.TrimPrefix(line, "additional properties "), " not allowed")
		}
		r.refuse(service, key, line)
	}
}

var (
	// pathRE finds a path in the library's messages.
	pathRE = regexp.MustCompile(`'?services[.\[]\S+`)
	// indexRE is the place in a list, which says nothing to a person.
	indexRE = regexp.MustCompile(`\.?\[\d*\]`)
)

// place splits a path of the library's, such as services.web.ports or
// services[web].ports, into the service and the key.
func (r *reader) place(path string) (service, key string) {
	rest, ok := strings.CutPrefix(path, "services.")
	if !ok {
		if rest, ok = strings.CutPrefix(path, "services["); !ok {
			return "", path
		}
		service, key, _ = strings.Cut(rest, "]")
		return service, strings.TrimPrefix(indexRE.ReplaceAllString(key, ""), ".")
	}
	rest = indexRE.ReplaceAllString(rest, "")
	// A service's name may have dots: the longest that fits is meant.
	for _, name := range r.services {
		if (rest == name || strings.HasPrefix(rest, name+".")) && len(name) > len(service) {
			service = name
		}
	}
	if service == "" {
		service, key, _ = strings.Cut(rest, ".")
		return service, key
	}
	return service, strings.TrimPrefix(strings.TrimPrefix(rest, service), ".")
}

// Describe writes a refusal as a sentence for an API error.
func Describe(f *hostingv1.ComposeFinding) string {
	var where []string
	for _, s := range []string{f.GetService(), f.GetKey()} {
		if s != "" {
			where = append(where, s)
		}
	}
	if len(where) == 0 {
		return f.GetMessage()
	}
	return fmt.Sprintf("%s: %s", strings.Join(where, ", "), f.GetMessage())
}

// Registry returns the registry that an image comes from, as a login names
// it: docker.io for Docker Hub.
func Registry(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return ""
	}
	return reference.Domain(named)
}
