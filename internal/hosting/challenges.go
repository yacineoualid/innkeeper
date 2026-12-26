// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// acmeChallenge is where a certificate authority looks for its record.
const acmeChallenge = "_acme-challenge."

// challengeValue is what such a record has: a SHA-256 in base64url (RFC 8555,
// section 8.4).
var challengeValue = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// edgeReported puts the records that the certificate authority wants to see into
// the zones, and takes them out once it has seen them. A server can ask for
// those only that the wildcards of its own sites need.
func (s *Service) edgeReported(ctx context.Context, tx pgx.Tx, q *db.Queries, node uuid.UUID, now time.Time) error {
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: edgeapi.Kind, ObjectID: node})
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	report := &agentv1.EdgeReport{}
	if err := proto.Unmarshal(row.Report, report); err != nil {
		return err
	}
	have, err := q.NodeChallenges(ctx, node)
	if err != nil || len(have)+len(report.GetChallenges()) == 0 {
		return err
	}
	wildcards, err := q.WildcardsOnNode(ctx, node)
	if err != nil {
		return err
	}
	var want []db.NodeChallengesRow
	for _, c := range report.GetChallenges() {
		below, ok := strings.CutPrefix(c.GetName(), acmeChallenge)
		i := slices.IndexFunc(wildcards, func(w db.WildcardsOnNodeRow) bool { return w.Name == "*."+below })
		if !ok || i < 0 || !challengeValue.MatchString(c.GetValue()) {
			s.log.WarnContext(ctx, "a server asked for a DNS record that none of its sites needs", "node", node, "name", c.GetName())
			continue
		}
		want = append(want, db.NodeChallengesRow{ZoneID: wildcards[i].ZoneID, Name: c.GetName(), Value: c.GetValue()})
	}
	changed := map[uuid.UUID]bool{}
	for _, c := range want {
		if !slices.Contains(have, c) {
			changed[c.ZoneID] = true
			if err := q.InsertZoneChallenge(ctx, db.InsertZoneChallengeParams{NodeID: node, ZoneID: c.ZoneID, Name: c.Name, Value: c.Value, Now: now}); err != nil {
				return err
			}
		}
	}
	for _, c := range have {
		if !slices.Contains(want, c) {
			changed[c.ZoneID] = true
			if err := q.DeleteZoneChallenge(ctx, db.DeleteZoneChallengeParams{NodeID: node, ZoneID: c.ZoneID, Name: c.Name, Value: c.Value}); err != nil {
				return err
			}
		}
	}
	for _, id := range sortedIDs(changed) {
		if _, err := q.ZoneOtherwise(ctx, db.ZoneOtherwiseParams{ID: id, Serial: serialAt(now), Now: now}); err != nil && !store.IsNotFound(err) {
			return err
		}
		if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()}); err != nil {
			return err
		}
	}
	return nil
}

// sortedIDs returns the IDs of a set in one order, in which locks are taken.
func sortedIDs(set map[uuid.UUID]bool) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}
