// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// message makes the descriptor of a message with the given fields, whose IDs
// name what is said; nil says nothing.
func message(t *testing.T, fields map[string]*optionsv1.Names) protoreflect.MessageDescriptor {
	t.Helper()
	m := &descriptorpb.DescriptorProto{Name: proto.String("M")}
	n := int32(0)
	for name, names := range fields {
		n++
		f := &descriptorpb.FieldDescriptorProto{
			Name: &name, Number: proto.Int32(n), Type: descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		}
		if names != nil {
			f.Options = &descriptorpb.FieldOptions{}
			proto.SetExtension(f.Options, optionsv1.E_Names, *names)
		}
		m.Field = append(m.Field, f)
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("x.proto"), Syntax: proto.String("proto3"), MessageType: []*descriptorpb.DescriptorProto{m},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return fd.Messages().Get(0)
}

// TestCheckNames: the control plane does not start with a method that
// customers could call and that does not say whose project it is about.
func TestCheckNames(t *testing.T) {
	site, part, public, staff, mine := optionsv1.Names_NAMES_SITE, optionsv1.Names_NAMES_PART, optionsv1.Names_NAMES_PUBLIC, optionsv1.Names_NAMES_STAFF, optionsv1.Names_NAMES_OWN
	for name, tc := range map[string]struct {
		fields map[string]*optionsv1.Names
		own    bool
		want   string
	}{
		"a site":                       {fields: map[string]*optionsv1.Names{"site_id": &site, "name": nil}},
		"one's own terminal":           {fields: map[string]*optionsv1.Names{"session_id": &mine}},
		"a list of one's own":          {own: true},
		"nothing":                      {fields: map[string]*optionsv1.Names{"name": nil}, want: "names no project"},
		"only a part":                  {fields: map[string]*optionsv1.Names{"run_id": &part}, want: "names no project"},
		"only an app of the catalogue": {fields: map[string]*optionsv1.Names{"app_id": &public}, want: "names no project"},
		"only a server":                {fields: map[string]*optionsv1.Names{"node_id": &staff}, want: "names no project"},
		"an ID that does not say":      {fields: map[string]*optionsv1.Names{"site_id": &site, "id": nil}, want: "does not say what it names"},
		"another that does not":        {fields: map[string]*optionsv1.Names{"site_id": &site, "other_ids": nil}, own: true, want: "does not say what it names"},
	} {
		err := checkNames(message(t, tc.fields), tc.own)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	r := Rule{Permission: PermNodesRead, Own: true}
	if err := r.Check(); err == nil {
		t.Error("own is taken for a method that only staff can call")
	}
}

type answers struct {
	StaffOnly
	next []any
}

func (a *answers) Still(context.Context, *Principal, Scope, string) (bool, error) {
	n := a.next[0]
	if len(a.next) > 1 {
		a.next = a.next[1:]
	}
	if err, ok := n.(error); ok {
		return false, err
	}
	return n == true, nil
}

// TestWatch: a look that fails now and then ends nothing; one that says no
// does, and so do three failures in a row.
func TestWatch(t *testing.T) {
	down := errors.New("the database is away")
	for name, tc := range map[string]struct {
		next []any
		ends bool
	}{
		"allowed":           {[]any{true}, false},
		"not any longer":    {[]any{true, true, false}, true},
		"a restart":         {[]any{true, down, down, true, down, down, true}, false},
		"away for too long": {[]any{true, down}, true},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		gone := Watch(ctx, &answers{next: tc.next}, time.Millisecond, &Principal{}, InProject(uuid.New()), PermHostingRead)
		wait := 10 * time.Second
		if !tc.ends {
			wait = 100 * time.Millisecond
		}
		select {
		case <-gone:
			if !tc.ends {
				t.Errorf("%s: it ended", name)
			}
		case <-time.After(wait):
			if tc.ends {
				t.Errorf("%s: it goes on", name)
			}
		}
		cancel()
	}
}

// TestPeopleLimit: each person who is not on the staff has a limit of their
// own.
func TestPeopleLimit(t *testing.T) {
	l := NewLimiter(2, time.Hour, nil)
	a, b := uuid.New(), uuid.New()
	for range 2 {
		if ok, _ := l.AllowPerson(a); !ok {
			t.Fatal("refused too early")
		}
	}
	if ok, wait := l.AllowPerson(a); ok || wait <= 0 {
		t.Errorf("a third call: %t, %v", ok, wait)
	}
	if ok, _ := l.AllowPerson(b); !ok {
		t.Error("somebody else is refused")
	}
}
