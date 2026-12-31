// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	needv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What happens if nobody does anything: nothing of it is wrong yet.

func diskID(node uuid.UUID, path string) string { return "disk:" + node.String() + ":" + path }

// diskPage is the page that says how a disk fills up, and what helps.
func diskPage(node uuid.UUID, path string) string {
	return "/console/servers/" + node.String() + "/disk?path=" + url.QueryEscape(path)
}

// disks are those of servers that are full within two weeks.
func (s *Service) disks(ctx context.Context, _ *db.Queries, _ *uuid.UUID) ([]need, error) {
	all, err := s.cfg.FillingUp(ctx)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, f := range all {
		if f.Path == "" {
			continue
		}
		what := f.Server
		if f.Path != "/" {
			what = "The disk " + f.Path + " of " + f.Server
		}
		out = append(out, need{
			id: diskID(f.NodeID, f.Path), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_DISK, urgency: soon, title: what + " fills up", why: filling(f), action: whatHelps, link: diskPage(f.NodeID, f.Path), until: f.FullAt,
		})
	}
	return out, nil
}

// filling is how full something is, and how fast it grows.
func filling(f monitor.Filling) string {
	return fmt.Sprintf("%.0f%% now, and %.1f%% more each day.", 100*float64(f.Used)/float64(f.Size), 100*float64(f.EachDay)/float64(f.Size))
}

// spaces are the host's own projects that are full within two weeks. A customer's is the customer's to see to.
func (s *Service) spaces(ctx context.Context, _ *db.Queries, _ *uuid.UUID) ([]need, error) {
	all, err := s.cfg.FillingUp(ctx)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, f := range all {
		if f.Project == uuid.Nil || f.CustomerID != nil {
			continue
		}
		out = append(out, need{
			id: spaceID(f.Project), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_SPACE, urgency: soon, title: "The space of the project " + f.Name + " runs out", why: filling(f), action: look, link: project(f.Project, ""), until: f.FullAt,
		})
	}
	return out, nil
}

// lowMoney are registrars at which there is less than what has to be renewed costs.
func (s *Service) lowMoney(ctx context.Context, _ *db.Queries, _ *uuid.UUID) ([]need, error) {
	all, err := s.cfg.LowMoney(ctx)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, l := range all {
		out = append(out, need{
			id: "low:" + l.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, urgency: soon, title: "Your money at " + l.Registrar + " runs low",
			why:    fmt.Sprintf("%s are there. %s within a month: %s.", amount(l.There.Units(), l.There.Currency()), plural(l.Domains, "A domain renews", "domains renew"), amount(l.Costs.Units(), l.Costs.Currency())),
			action: look, link: "/console/sales/domains", until: l.First,
		})
	}
	return out, nil
}

// cards are those of customers that run out before the next bill.
func (s *Service) cards(ctx context.Context, q *db.Queries, of *uuid.UUID) ([]need, error) {
	rows, err := q.CardsThatNeed(ctx, db.CardsThatNeedParams{Today: s.cfg.Now().UTC().Truncate(24 * time.Hour), ResellerID: of})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	names := make([]string, 0, few)
	for _, r := range rows[:min(len(rows), few)] {
		names = append(names, r.CustomerName)
	}
	n := need{
		id: "cards", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_CARD, urgency: soon, title: "The card of " + rows[0].CustomerName + " runs out before the next bill",
		why:    "They keep it for their bills. Without another one, the next bill waits.",
		action: look, link: "/console/customers/" + rows[0].CustomerID.String(), count: len(rows), size: int64(len(rows)), until: rows[0].NextOn,
	}
	if len(rows) > 1 {
		n.title, n.link, n.action = "The cards of "+number(len(rows))+" customers run out before the next bill", "/console/customers", lookAll
		n.why = strings.Join(names, ", ")
		if len(rows) > few {
			n.why += ", and " + number(len(rows)-few) + " more"
		}
		n.why += "."
	}
	return []need{n}, nil
}
