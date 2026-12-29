// SPDX-License-Identifier: AGPL-3.0-only

// Package openapi makes the description of the paths for programs (ADR-0057): an OpenAPI 3.1 document
// out of the contract, with the contract's own words. It runs when code is generated.
package openapi

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// Document is an OpenAPI document, as far as we write one.
type Document struct {
	OpenAPI    string                           `json:"openapi"`
	Info       Info                             `json:"info"`
	Servers    []map[string]string              `json:"servers"`
	Security   []map[string][]string            `json:"security"`
	Tags       []Tag                            `json:"tags"`
	Paths      map[string]map[string]*Operation `json:"paths"`
	Webhooks   map[string]any                   `json:"webhooks,omitempty"`
	Components Components                       `json:"components"`
}

// Info says what a document is of.
type Info struct {
	Title       string            `json:"title"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	License     map[string]string `json:"license"`
}

// hookAbout is what others read of our webhooks.
const hookAbout = "What happened, as we send it to the addresses that the host's owners have chosen. It goes by Standard Webhooks (https://www.standardwebhooks.com), " +
	"with the headers webhook-id, webhook-timestamp and webhook-signature. Look at the signature before you believe it. The same event can come twice, with the same ID, and events can come in another order."

// webhook is the one kind of call that goes the other way.
func webhook() map[string]any {
	return map[string]any{"event": map[string]any{"post": map[string]any{
		"operationId": "event", "summary": "Tells you what happened", "description": hookAbout, "security": []any{},
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]string{"$ref": "#/components/schemas/Event"}}}},
		"responses":   map[string]any{"2XX": map[string]string{"description": "It has arrived. With anything else, it comes again."}},
	}}}
}

// Tag is an area.
type Tag struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Operation is a call.
type Operation struct {
	OperationID string         `json:"operationId"`
	Tags        []string       `json:"tags"`
	Summary     string         `json:"summary"`
	Description string         `json:"description,omitempty"`
	Needs       Needs          `json:"x-innkeeper-needs"`
	Parameters  []Parameter    `json:"parameters,omitempty"`
	RequestBody map[string]any `json:"requestBody,omitempty"`
	Responses   map[string]any `json:"responses"`
}

// Needs is what has to be ticked for a program, and whose programs can call it.
type Needs struct {
	Area  string `json:"area"`
	Level string `json:"level"`
	// For has "host", "reseller", "customer" and "project", as far as it is for programs there.
	For []string `json:"for"`
}

// Parameter is one in a path, a query or a header.
type Parameter struct {
	Name        string  `json:"name"`
	In          string  `json:"in"`
	Required    bool    `json:"required,omitempty"`
	Description string  `json:"description,omitempty"`
	Schema      *Schema `json:"schema"`
}

// Schema says what a value looks like.
type Schema struct {
	Ref             string             `json:"$ref,omitempty"`
	Type            string             `json:"type,omitempty"`
	Format          string             `json:"format,omitempty"`
	ContentEncoding string             `json:"contentEncoding,omitempty"`
	Description     string             `json:"description,omitempty"`
	Enum            []string           `json:"enum,omitempty"`
	Items           *Schema            `json:"items,omitempty"`
	Properties      map[string]*Schema `json:"properties,omitempty"`
	Additional      *Schema            `json:"additionalProperties,omitempty"`
	Minimum         *int               `json:"minimum,omitempty"`
	Required        []string           `json:"required,omitempty"`
}

// Components are what the operations share.
type Components struct {
	SecuritySchemes map[string]any     `json:"securitySchemes"`
	Schemas         map[string]*Schema `json:"schemas"`
}

const about = "What programs of others can do with Innkeeper. Each program has a key, which stands in the header Authorization, after the word Bearer. " +
	"What it can do is what somebody has ticked for it: each call says which area it needs, and how much of it.\n\n" +
	"Answers have all fields, also those that are empty; a time or an object that is not there is left out. Large whole numbers are texts, as JavaScript cannot hold them. " +
	"New fields come without notice, so a program must not mind those that it does not know. A project is called account in some places.\n\n" +
	"If something is wrong, the status says so, and the body has a code for programs and a message for people."

// Make makes the document of a contract that has its comments.
func Make(files *protoregistry.Files) (*Document, error) {
	d := &Document{
		OpenAPI: "3.1.0", Info: Info{Title: "Innkeeper", Version: "v1", Description: about, License: map[string]string{"name": "Apache-2.0", "identifier": "Apache-2.0"}},
		Servers: []map[string]string{{"url": "/api/v1"}}, Security: []map[string][]string{{"key": {}}},
		Paths: map[string]map[string]*Operation{}, Webhooks: webhook(),
		Components: Components{
			SecuritySchemes: map[string]any{"key": map[string]string{"type": "http", "scheme": "bearer", "bearerFormat": "ikp_…"}},
			Schemas: map[string]*Schema{"Problem": {Type: "object", Description: "What went wrong.", Required: []string{"code", "message"}, Properties: map[string]*Schema{
				"code":    {Type: "string", Description: "A word for programs.", Enum: []string{"invalid_argument", "failed_precondition", "unauthenticated", "permission_denied", "not_found", "already_exists", "aborted", "resource_exhausted", "unimplemented", "internal", "unavailable", "unknown"}},
				"message": {Type: "string", Description: "A sentence for people. It can change."},
				"details": {Type: "array", Description: "More about it, such as which record is wrong.", Items: &Schema{Type: "object", Properties: map[string]*Schema{"type": {Type: "string"}, "value": {}}}},
			}}},
		},
	}
	m := &maker{d: d, seen: map[protoreflect.FullName]bool{}, from: map[string]protoreflect.FullName{}, fields: map[string]string{}}
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		m.learn(fd.Messages())
		return true
	})
	areas := map[string]auth.Area{}
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			methods := fd.Services().Get(i).Methods()
			for j := range methods.Len() {
				if md := methods.Get(j); auth.ProgramOf(md) != nil {
					a := m.operation(md)
					areas[a.ID] = a
				}
			}
		}
		return true
	})
	for _, a := range areas {
		d.Tags = append(d.Tags, Tag{Name: a.Name, Description: a.About + "."})
	}
	slices.SortFunc(d.Tags, func(a, b Tag) int { return strings.Compare(a.Name, b.Name) })
	return d, m.err
}

type maker struct {
	d    *Document
	seen map[protoreflect.FullName]bool
	// from is of which message a schema is, by its short name.
	from map[string]protoreflect.FullName
	// fields are the names of all fields as JSON has them, by those in the contract.
	fields map[string]string
	err    error
}

func (m *maker) learn(ms protoreflect.MessageDescriptors) {
	for i := range ms.Len() {
		for j := range ms.Get(i).Fields().Len() {
			f := ms.Get(i).Fields().Get(j)
			m.fields[string(f.Name())] = f.JSONName()
		}
		m.learn(ms.Get(i).Messages())
	}
}

var braces = regexp.MustCompile(`\{([a-z0-9_]+)\}`)

// whose is what programs besides the host's are called.
var whose = map[auth.Where]string{auth.ForReseller: "reseller", auth.ForCustomer: "customer", auth.ForProject: "project"}

func (m *maker) operation(md protoreflect.MethodDescriptor) auth.Area {
	verb, path := auth.PathOf(auth.ProgramOf(md))
	area, level, also := auth.Needs(md)
	fields := md.Input().Fields()
	op := &Operation{
		OperationID: strings.ToLower(string(md.Name())[:1]) + string(md.Name())[1:], Tags: []string{area.Name},
		Needs: Needs{Area: area.ID, Level: level.String(), For: []string{"host"}},
	}
	for _, w := range also {
		op.Needs.For = append(op.Needs.For, whose[w])
	}
	op.Summary, op.Description = split(string(md.Name()), m.wordsOf(md))
	inPath := map[protoreflect.Name]bool{}
	path = braces.ReplaceAllStringFunc(path, func(s string) string {
		f := fields.ByName(protoreflect.Name(s[1 : len(s)-1]))
		if f == nil {
			m.err = cmp.Or(m.err, fmt.Errorf("%s has %s in its path, and not in its request", md.FullName(), s))
			return s
		}
		inPath[f.Name()] = true
		op.Parameters = append(op.Parameters, Parameter{Name: f.JSONName(), In: "path", Required: true, Description: m.wordsOf(f), Schema: &Schema{Type: "string"}})
		return "{" + f.JSONName() + "}"
	})
	if verb == "GET" || verb == "DELETE" {
		for i := range fields.Len() {
			if f := fields.Get(i); !inPath[f.Name()] {
				s := m.field(f)
				words := s.Description
				s.Description = ""
				op.Parameters = append(op.Parameters, Parameter{Name: f.JSONName(), In: "query", Description: words, Schema: s})
			}
		}
	} else if s := m.object(md.Input(), inPath); len(s.Properties) > 0 {
		op.RequestBody = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": s}}}
	}
	if verb != "GET" {
		op.Parameters = append(op.Parameters, Parameter{
			Name: "Idempotency-Key", In: "header", Schema: &Schema{Type: "string"},
			Description: "A text of your choice, a new one for each call. If the same comes again within a day, nothing is done twice, and the answer is that of the first.",
		})
	}
	op.Responses = map[string]any{
		"200":     map[string]any{"description": "It was done.", "content": map[string]any{"application/json": map[string]any{"schema": m.object(md.Output(), nil)}}},
		"default": map[string]any{"description": "It was not done.", "content": map[string]any{"application/json": map[string]any{"schema": &Schema{Ref: "#/components/schemas/Problem"}}}},
	}
	if m.d.Paths[path] == nil {
		m.d.Paths[path] = map[string]*Operation{}
	}
	if m.d.Paths[path][strings.ToLower(verb)] != nil {
		m.err = cmp.Or(m.err, fmt.Errorf("%s %s is there twice", verb, path))
	}
	m.d.Paths[path][strings.ToLower(verb)] = op
	return area
}

// object is a message with its fields, but for some.
func (m *maker) object(md protoreflect.MessageDescriptor, without map[protoreflect.Name]bool) *Schema {
	s := &Schema{Type: "object", Properties: map[string]*Schema{}}
	for i := range md.Fields().Len() {
		if f := md.Fields().Get(i); !without[f.Name()] {
			s.Properties[f.JSONName()] = m.field(f)
		}
	}
	return s
}

var zero = 0

func (m *maker) field(f protoreflect.FieldDescriptor) *Schema {
	words := m.wordsOf(f)
	if opts, ok := f.Options().(*descriptorpb.FieldOptions); ok {
		if staff, _ := proto.GetExtension(opts, optionsv1.E_StaffOnly).(bool); staff {
			words = strings.TrimSpace(words + " Only programs of the host get this.")
		}
	}
	var s *Schema
	switch {
	case f.IsMap():
		s = &Schema{Type: "object", Additional: m.value(f.MapValue())}
	case f.IsList():
		s = &Schema{Type: "array", Items: m.value(f)}
	default:
		s = m.value(f)
	}
	s.Description = words
	return s
}

func (m *maker) value(f protoreflect.FieldDescriptor) *Schema {
	switch f.Kind() {
	case protoreflect.BoolKind:
		return &Schema{Type: "boolean"}
	case protoreflect.StringKind:
		return &Schema{Type: "string"}
	case protoreflect.BytesKind:
		return &Schema{Type: "string", ContentEncoding: "base64"}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return &Schema{Type: "integer", Format: "int32"}
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return &Schema{Type: "integer", Format: "int64", Minimum: &zero}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind, protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return &Schema{Type: "string", Format: "int64"}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return &Schema{Type: "number"}
	case protoreflect.EnumKind:
		return &Schema{Ref: m.enum(f.Enum())}
	case protoreflect.MessageKind, protoreflect.GroupKind:
		if f.Message().FullName() == "google.protobuf.Timestamp" {
			return &Schema{Type: "string", Format: "date-time"}
		}
		return &Schema{Ref: m.message(f.Message())}
	}
	m.err = cmp.Or(m.err, fmt.Errorf("%s has a kind that is not known", f.FullName()))
	return &Schema{}
}

// name returns the reference to a schema, and whether it has to be made.
func (m *maker) name(d protoreflect.Descriptor) (short string, first bool) {
	short = string(d.Name())
	if of, ok := m.from[short]; ok && of != d.FullName() {
		m.err = cmp.Or(m.err, fmt.Errorf("%s and %s have the same short name", of, d.FullName()))
	}
	first = !m.seen[d.FullName()]
	m.seen[d.FullName()], m.from[short] = true, d.FullName()
	return short, first
}

func (m *maker) message(md protoreflect.MessageDescriptor) string {
	short, first := m.name(md)
	if first {
		s := m.object(md, nil)
		s.Description = m.wordsOf(md)
		m.d.Components.Schemas[short] = s
	}
	return "#/components/schemas/" + short
}

func (m *maker) enum(ed protoreflect.EnumDescriptor) string {
	short, first := m.name(ed)
	if first {
		s := &Schema{Type: "string", Description: m.wordsOf(ed)}
		var said []string
		for i := range ed.Values().Len() {
			v := ed.Values().Get(i)
			s.Enum = append(s.Enum, string(v.Name()))
			if w := m.wordsOf(v); w != "" {
				said = append(said, "- "+string(v.Name())+": "+w)
			}
		}
		if len(said) > 0 {
			s.Description = strings.TrimSpace(s.Description + "\n\n" + strings.Join(said, "\n"))
		}
		m.d.Components.Schemas[short] = s
	}
	return "#/components/schemas/" + short
}

var (
	snake   = regexp.MustCompile(`\b[a-z]+(?:_[a-z0-9]+)+\b`)
	codes   = regexp.MustCompile(`\b(InvalidArgument|FailedPrecondition|PermissionDenied|Unauthenticated|NotFound|AlreadyExists|Aborted|ResourceExhausted|Unavailable|Unimplemented)\b`)
	capital = regexp.MustCompile(`([a-z])([A-Z])`)
	records = regexp.MustCompile(` ?\((?:see )?ADR-\d{4}[^)]*\)`)
	wrapped = regexp.MustCompile(`(\S)\n(\S)`)
)

// wordsOf are the contract's words about something, without what is for ourselves, and with the names
// that things have in JSON.
func (m *maker) wordsOf(d protoreflect.Descriptor) string {
	s := d.ParentFile().SourceLocations().ByDescriptor(d).LeadingComments
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	s = strings.TrimSpace(strings.Join(lines, "\n"))
	// Lines that go on are one; lists stay as they are.
	for {
		t := wrapped.ReplaceAllStringFunc(s, func(m string) string {
			if strings.HasSuffix(m, "-") || strings.HasSuffix(m, "*") {
				return m
			}
			return m[:strings.IndexByte(m, '\n')] + " " + m[strings.IndexByte(m, '\n')+1:]
		})
		if t == s {
			break
		}
		s = t
	}
	s = records.ReplaceAllString(s, "")
	s = snake.ReplaceAllStringFunc(s, func(w string) string { return cmp.Or(m.fields[w], w) })
	return codes.ReplaceAllStringFunc(s, func(w string) string {
		return strings.ToLower(capital.ReplaceAllString(w, "${1}_${2}"))
	})
}

// split makes a line and the rest of a method's words: "ListSites returns the sites. More." becomes
// "Returns the sites" and "More."
func split(name, words string) (summary, rest string) {
	words = strings.TrimSpace(strings.TrimPrefix(words, name))
	if words == "" {
		return name, ""
	}
	summary = words
	for i := 0; i < len(words); i++ {
		if words[i] == '.' && (i+1 == len(words) || words[i+1] == ' ' || words[i+1] == '\n') {
			summary, rest = words[:i], strings.TrimSpace(words[i+1:])
			break
		}
	}
	return strings.ToUpper(summary[:1]) + summary[1:], rest
}

// Encode writes the document, always the same way.
func (d *Document) Encode() ([]byte, error) {
	b, err := json.MarshalIndent(d, "", " ")
	return append(b, '\n'), err
}
