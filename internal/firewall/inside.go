// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"connectrpc.com/connect/v2"

	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// maxInside is how many addresses can be open for customers' projects. With more, one opens
// networks.
const maxInside = 50

// insideAddress is one as it is kept.
type insideAddress struct {
	Address string `json:"address"`
	Note    string `json:"note,omitempty"`
}

func readInside(b []byte) ([]*firewallv1.InsideAddress, error) {
	var kept []insideAddress
	if err := json.Unmarshal(b, &kept); err != nil {
		return nil, err
	}
	out := make([]*firewallv1.InsideAddress, len(kept))
	for i, a := range kept {
		out[i] = &firewallv1.InsideAddress{Address: a.Address, Note: a.Note}
	}
	return out, nil
}

// SetInsideAddresses opens addresses in a server's own network for customers' projects (ADR-0052,
// decision 19).
func (s *Service) SetInsideAddresses(ctx context.Context, req *firewallv1.SetInsideAddressesRequest) (*firewallv1.SetInsideAddressesResponse, error) {
	bad := func(format string, args ...any) error {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
	}
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if len(req.GetAddresses()) > maxInside {
		return nil, bad("open at most %d addresses, or use networks", maxInside)
	}
	kept, names := []insideAddress{}, []string{}
	for _, a := range req.GetAddresses() {
		address, err := inside.Check(a.GetAddress())
		if err != nil {
			return nil, bad("%v", err)
		}
		note := strings.TrimSpace(a.GetNote())
		if len([]rune(note)) > maxNote || strings.ContainsFunc(note, unicode.IsControl) {
			return nil, bad("%s: say in one line of at most %d characters what is there", address, maxNote)
		}
		if slices.Contains(names, address) {
			return nil, bad("%s is in the list twice", address)
		}
		kept, names = append(kept, insideAddress{Address: address, Note: note}), append(names, address)
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return nil, s.fail(ctx, "write the addresses", err)
	}
	n, err := s.server(ctx, s.store.Queries(), req.GetNodeId())
	if err != nil {
		return nil, s.fail(ctx, "read the server", err)
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if removed, err := nodes.LockNode(ctx, q, n.ID); err != nil {
			return err
		} else if removed {
			return errNoServer
		}
		// It has a firewall from here on, if it is new.
		if _, err := s.place(ctx, q, n.ID); err != nil {
			return err
		}
		if err := q.SetInside(ctx, db.SetInsideParams{NodeID: n.ID, Inside: b}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionInsideChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "addresses": strings.Join(names, ", ")},
		}); err != nil {
			return err
		}
		_, err := s.place(ctx, q, n.ID)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "open addresses for customers' projects", err)
	}
	s.nodes.Notify(n.ID)
	return &firewallv1.SetInsideAddressesResponse{}, nil
}
