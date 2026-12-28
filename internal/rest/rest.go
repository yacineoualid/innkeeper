// SPDX-License-Identifier: AGPL-3.0-only

// Package rest has paths for programs of others below /api/v1 (ADR-0057). Each is a method of
// Innkeeper's own contract, which says the path: a call is made into one of that method, goes the way
// that all calls go, with every check on it, and its answer comes back as JSON.
package rest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/yacineoualid/innkeeper/internal/auth"
)

// Prefix is where the paths begin.
const Prefix = "/api/v1"

const (
	// largest is how large a request may be. None has files in it.
	largest = 4 << 20
	// mostValues is how many values a query may have.
	mostValues = 100
)

// Config configures the paths.
type Config struct {
	// API is what serves the contract's methods, at /package.Service/Method.
	API http.Handler
	// Once has a call done once that comes twice. With nil, the header for it is refused.
	Once Once
	// Description is the OpenAPI document.
	Description []byte
	Log         *slog.Logger
}

// call is a method with its path.
type call struct {
	desc       protoreflect.MethodDescriptor
	verb, path string
	// inPath are the fields that stand in the path.
	inPath []protoreflect.FieldDescriptor
}

var braces = regexp.MustCompile(`\{([a-z0-9_]+)\}`)

// calls returns every method that programs may call, by its path.
func calls(files *protoregistry.Files) ([]call, error) {
	var out []call
	var errs []error
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package()), "innkeeper.") {
			return true
		}
		for i := range fd.Services().Len() {
			methods := fd.Services().Get(i).Methods()
			for j := range methods.Len() {
				how := auth.ProgramOf(methods.Get(j))
				if how == nil {
					continue
				}
				c := call{desc: methods.Get(j)}
				c.verb, c.path = auth.PathOf(how)
				if err := c.check(); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", c.desc.FullName(), err))
				}
				out = append(out, c)
			}
		}
		return true
	})
	slices.SortFunc(out, func(a, b call) int { return strings.Compare(a.path+" "+a.verb, b.path+" "+b.verb) })
	return out, errors.Join(errs...)
}

// check finds the path's fields, and reports what cannot be put into a request.
func (c *call) check() error {
	fields := c.desc.Input().Fields()
	for _, m := range braces.FindAllStringSubmatch(c.path, -1) {
		f := fields.ByName(protoreflect.Name(m[1]))
		if f == nil || f.Kind() != protoreflect.StringKind || f.IsList() {
			return fmt.Errorf("the path has %s, which is no text in the request", m[0])
		}
		c.inPath = append(c.inPath, f)
	}
	if strings.ContainsAny(braces.ReplaceAllString(c.path, ""), "{}") {
		return fmt.Errorf("the path %s cannot be read", c.path)
	}
	if c.body() {
		return nil
	}
	for i := range fields.Len() {
		if f := fields.Get(i); f.IsMap() || f.Message() != nil && f.Message().FullName() != "google.protobuf.Timestamp" {
			return fmt.Errorf("%s does not fit into a query", f.Name())
		}
	}
	return nil
}

// body reports whether a call has a body. Otherwise all that is not in its path is in the query.
func (c *call) body() bool { return c.verb != http.MethodGet && c.verb != http.MethodDelete }

type server struct {
	cfg Config
	mux *http.ServeMux
}

// New returns what serves all below Prefix.
func New(cfg Config) (http.Handler, error) {
	s := &server{cfg: cfg, mux: http.NewServeMux()}
	all, err := calls(protoregistry.GlobalFiles)
	if err != nil {
		return nil, fmt.Errorf("the paths for programs: %w", err)
	}
	for _, c := range all {
		s.mux.HandleFunc(c.verb+" "+Prefix+c.path, func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, c) })
	}
	s.mux.HandleFunc("GET "+Prefix+"/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(cfg.Description)
	})
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Go's router would tidy this up, and send the program to another path: without an ID that it
	// thinks it gave.
	if p := r.URL.Path; path.Clean(p) != p {
		fail(w, http.StatusNotFound, "not_found", "something is missing in the path, or is too much: "+r.URL.EscapedPath())
		return
	}
	if _, pattern := s.mux.Handler(r); pattern != "" {
		s.mux.ServeHTTP(w, r)
		return
	}
	// Go's router answers in plain text. It knows whether the path has other verbs.
	k := &kept{header: http.Header{}}
	s.mux.ServeHTTP(k, r)
	if allow := k.header.Get("Allow"); k.status == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", allow)
		fail(w, http.StatusMethodNotAllowed, "unimplemented", "this path takes "+allow+", and not "+r.Method)
		return
	}
	fail(w, http.StatusNotFound, "not_found", "there is no such path: "+Prefix+"/openapi.json has all of them")
}

// problem is what went wrong, as others get it.
type problem struct {
	// Code is a word for programs, and Message a sentence for people.
	Code    string           `json:"code"`
	Message string           `json:"message"`
	Details []map[string]any `json:"details,omitempty"`
}

func write(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Innkeeper"`)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body) //nolint:gosec // it is JSON, and says so; no browser takes it for a page (nosniff)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	write(w, status, problemOf(problem{Code: code, Message: message}))
}

func problemOf(p problem) []byte {
	b, err := json.Marshal(p)
	if err != nil {
		return []byte(`{"code":"internal","message":"something went wrong"}`)
	}
	return b
}

func (s *server) serve(w http.ResponseWriter, r *http.Request, c call) {
	if len(r.Header.Values("Authorization")) == 0 {
		fail(w, http.StatusUnauthorized, "unauthenticated", "a key is needed: send it in the header Authorization, after the word Bearer")
		return
	}
	in, err := c.request(w, r)
	if err != nil {
		var too *http.MaxBytesError
		if errors.As(err, &too) {
			fail(w, http.StatusRequestEntityTooLarge, "resource_exhausted", "the request is too large")
			return
		}
		fail(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	wanted, err := proto.MarshalOptions{Deterministic: true}.Marshal(in)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_argument", "the request cannot be read")
		return
	}
	if key := r.Header.Values(onceHeader); len(key) > 0 && c.verb != http.MethodGet {
		s.once(w, r, c, key, wanted)
		return
	}
	a := s.ask(r.Context(), r, c, wanted)
	a.to(w)
}

// answer is what a method said, as others get it.
type answer struct {
	status int
	body   []byte
	// wait is how many seconds to wait before asking again.
	wait string
}

func (a answer) to(w http.ResponseWriter) {
	if a.wait != "" {
		w.Header().Set("Retry-After", a.wait)
	}
	write(w, a.status, a.body)
}

// ask calls the method, as whoever has the key of r.
func (s *server) ask(ctx context.Context, r *http.Request, c call, request []byte) answer {
	broken := answer{status: http.StatusInternalServerError, body: problemOf(problem{Code: "internal", Message: "something went wrong; the control plane's log says what"})}
	inner, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+string(c.desc.Parent().FullName())+"/"+string(c.desc.Name()), bytes.NewReader(request))
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "could not make a call of a path", "path", c.path, "error", err)
		return broken
	}
	inner.RemoteAddr = r.RemoteAddr
	inner.Header.Set("Content-Type", "application/proto")
	inner.Header.Set("Connect-Protocol-Version", "1")
	// The key, and nothing else: no cookie of a browser goes along.
	for _, v := range r.Header.Values("Authorization") {
		inner.Header.Add("Authorization", v)
	}
	k := &kept{header: http.Header{}}
	s.cfg.API.ServeHTTP(k, inner)
	if k.status != http.StatusOK && k.status != 0 {
		return answer{status: k.status, body: problemFrom(k.body.Bytes(), k.status), wait: k.header.Get("Retry-After")}
	}
	out := dynamicpb.NewMessage(c.desc.Output())
	if err := proto.Unmarshal(k.body.Bytes(), out); err != nil {
		s.cfg.Log.ErrorContext(ctx, "could not read what a method answered", "method", c.desc.FullName(), "error", err)
		return broken
	}
	// Nothing is left out that is empty or false: a program must not have to guess.
	b, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(out)
	if err == nil {
		// protojson puts in blanks by chance, so that nobody relies on them.
		var tidy bytes.Buffer
		if err = json.Compact(&tidy, b); err == nil {
			return answer{status: http.StatusOK, body: tidy.Bytes()}
		}
	}
	s.cfg.Log.ErrorContext(ctx, "could not write what a method answered", "method", c.desc.FullName(), "error", err)
	return broken
}

// problemFrom makes a problem of an error as the contract's methods have it.
func problemFrom(body []byte, status int) []byte {
	var e struct {
		Code, Message string
		Details       []struct{ Type, Value string }
	}
	if json.Unmarshal(body, &e) != nil || e.Code == "" {
		return problemOf(problem{Code: "unknown", Message: strings.ToLower(http.StatusText(status))})
	}
	p := problem{Code: e.Code, Message: e.Message}
	for _, d := range e.Details {
		mt, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(d.Type))
		if err != nil {
			continue
		}
		b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(d.Value, "="))
		if err != nil {
			continue
		}
		m := mt.New().Interface()
		if proto.Unmarshal(b, m) != nil {
			continue
		}
		var v any
		if j, err := protojson.Marshal(m); err != nil || json.Unmarshal(j, &v) != nil {
			continue
		}
		p.Details = append(p.Details, map[string]any{"type": string(mt.Descriptor().Name()), "value": v})
	}
	return problemOf(p)
}

// request makes a method's request of path, query and body.
func (c *call) request(w http.ResponseWriter, r *http.Request) (proto.Message, error) {
	in := dynamicpb.NewMessage(c.desc.Input())
	if c.body() {
		if err := c.read(in, w, r); err != nil {
			return nil, err
		}
	} else if err := c.query(in, r); err != nil {
		return nil, err
	}
	for _, f := range c.inPath {
		v := r.PathValue(string(f.Name()))
		if v == "" {
			return nil, fmt.Errorf("%s is missing in the path", f.JSONName())
		}
		if in.Has(f) && in.Get(f).String() != v {
			return nil, fmt.Errorf("%s is another one in the request than in the path", f.JSONName())
		}
		in.Set(f, protoreflect.ValueOfString(v))
	}
	return in, nil
}

func (c *call) read(in *dynamicpb.Message, w http.ResponseWriter, r *http.Request) error {
	if len(r.URL.RawQuery) > 0 {
		return errors.New("this call has a body, and nothing in the query")
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, largest))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if t, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(t), "application/json") {
		return errors.New("the body has to be JSON: say so in the header Content-Type, as application/json")
	}
	if err := protojson.Unmarshal(b, in); err != nil {
		return errors.New("the body does not fit: " + reason(err))
	}
	return nil
}

var where = regexp.MustCompile(`^\(line \d+:\d+\): `)

// reason is what protojson says, without what it puts in by chance.
func reason(err error) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.ReplaceAll(err.Error(), "\u00a0", " "), "proto:"))
}

// query reads what is not in the path of a call without a body. Names are those of the JSON, or as
// they stand in the contract.
func (c *call) query(in *dynamicpb.Message, r *http.Request) error {
	values := r.URL.Query()
	fields := map[string]any{}
	n := 0
	for name, vs := range values {
		if n += len(vs); n > mostValues {
			return errors.New("that are too many values in the query")
		}
		f := c.desc.Input().Fields().ByJSONName(name)
		if f == nil {
			f = c.desc.Input().Fields().ByName(protoreflect.Name(name))
		}
		if f == nil {
			return fmt.Errorf("there is no %q in the query", name)
		}
		if f.IsList() {
			list, _ := fields[f.JSONName()].([]any)
			for _, v := range vs {
				list = append(list, asJSON(f, v))
			}
			fields[f.JSONName()] = list
			continue
		}
		if _, twice := fields[f.JSONName()]; twice || len(vs) != 1 {
			return fmt.Errorf("%s stands more than once in the query", f.JSONName())
		}
		fields[f.JSONName()] = asJSON(f, vs[0])
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if err := protojson.Unmarshal(b, in); err != nil {
		return errors.New("the query does not fit: " + where.ReplaceAllString(reason(err), ""))
	}
	return nil
}

// asJSON is a value of a query as it would stand in JSON. Numbers may be texts there.
func asJSON(f protoreflect.FieldDescriptor, v string) any {
	if f.Kind() == protoreflect.BoolKind {
		switch v {
		case "true", "1", "":
			return true
		case "false", "0":
			return false
		}
	}
	return v
}

// kept is a response that stays here.
type kept struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (k *kept) Header() http.Header { return k.header }

func (k *kept) WriteHeader(status int) {
	if k.status == 0 {
		k.status = status
	}
}

func (k *kept) Write(b []byte) (int, error) { return k.body.Write(b) }
