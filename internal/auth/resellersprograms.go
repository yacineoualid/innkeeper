// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Programs of resellers (ADR-0069, decision 21). To the check, one is as an owner of the reseller. There is one
// reseller that it can be about, and at most one firm. So a request that could say whose something is, and does not,
// is about these: what is written for a host works for a reseller, too, such as a list of all customers.

// about is whose something is about which a request says nothing, for the program of a reseller.
type about struct{ reseller, firm uuid.UUID }

// aboutThem returns whose a call is that says nothing of it; nil for all but programs of resellers.
func aboutThem(p *Principal) *about {
	if p.Program == nil || p.Program.Reseller == uuid.Nil {
		return nil
	}
	return &about{p.Program.Reseller, p.Program.Firm}
}

// fill says in a request whose it is about. A program can only be held to more by it: what is filled in is their
// own, and all that is named besides has to be theirs as well.
func (a *about) fill(m protoreflect.Message) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Kind() != protoreflect.StringKind || fd.IsList() || fd.IsMap() || m.Get(fd).String() != "" {
			continue
		}
		id := uuid.Nil
		switch namesOf(fd) {
		case optionsv1.Names_NAMES_RESELLER:
			id = a.reseller
		case optionsv1.Names_NAMES_SELLER:
			id = a.firm
		}
		if id != uuid.Nil {
			m.Set(fd, protoreflect.ValueOfString(id.String()))
		}
	}
}

// aboutStream fills in the requests of a call.
type aboutStream struct {
	connect.ServerStream
	about *about
}

func (s *aboutStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	if m, ok := msg.(proto.Message); ok {
		s.about.fill(m.ProtoReflect())
	}
	return nil
}

// ResellerOfProgram returns the reseller whose program calls, or false if it is none.
func ResellerOfProgram(ctx context.Context) (uuid.UUID, bool) {
	p, ok := PrincipalFrom(ctx)
	if !ok || p.Program == nil || p.Program.Reseller == uuid.Nil {
		return uuid.Nil, false
	}
	return p.Program.Reseller, true
}
