// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ListSiteTraffic returns how many requests each of a project's sites had over
// some time.
func (s *Service) ListSiteTraffic(ctx context.Context, req *monitorv1.ListSiteTrafficRequest) (*monitorv1.ListSiteTrafficResponse, error) {
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	sp, from, until, err := s.window(req.GetRange())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	if err := project(ctx, q, id); err != nil {
		return nil, s.fail(ctx, "read the project", err)
	}
	rows, err := q.SiteTotals(ctx, db.SiteTotalsParams{AccountID: id, Minutes: sp.minutes, Since: from, Until: until})
	if err != nil {
		return nil, s.fail(ctx, "read the requests to a project's sites", err)
	}
	out := &monitorv1.ListSiteTrafficResponse{}
	for _, r := range rows {
		out.Sites = append(out.Sites, &monitorv1.SiteTraffic{
			SiteId: r.ID.String(), Name: r.Name, Requests: size(r.Requests), Failed: size(r.Failed), FromCache: size(r.Kept),
			TypicalTime: within(times{r.Time1, r.Time2, r.Time3, r.Time4, r.Time5, r.Time6, r.Time7, r.Time8}, 0.5),
			Watched:     r.Watched, Health: health(r),
		})
	}
	return out, nil
}

func health(r db.SiteTotalsRow) *monitorv1.SiteHealth {
	if r.CheckedAt == nil {
		return nil
	}
	return &monitorv1.SiteHealth{
		CheckedAt: timestamppb.New(*r.CheckedAt), Problem: value(r.Problem), Took: durationpb.New(time.Duration(r.TookMs.Int32) * time.Millisecond),
	}
}

// GetSiteTraffic returns a site's requests over some time.
func (s *Service) GetSiteTraffic(ctx context.Context, req *monitorv1.GetSiteTrafficRequest) (*monitorv1.GetSiteTrafficResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	sp, from, until, err := s.window(req.GetRange())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	site, err := q.SiteAndServer(ctx, id)
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeNotFound, "no site has this ID")
	}
	if err != nil {
		return nil, s.fail(ctx, "read the site", err)
	}
	rows, err := q.SitePoints(ctx, db.SitePointsParams{
		Step: sp.step.Seconds(), SiteID: id, NodeID: site.NodeID, Minutes: sp.minutes, Since: from, Until: until,
	})
	if err != nil {
		return nil, s.fail(ctx, "read a site's requests", err)
	}
	out := &monitorv1.GetSiteTrafficResponse{Window: windowMessage(sp, from, until)}
	for _, r := range rows {
		t := times{r.Time1, r.Time2, r.Time3, r.Time4, r.Time5, r.Time6, r.Time7, r.Time8}
		out.Points = append(out.Points, &monitorv1.SitePoint{
			At: timestamppb.New(r.StepAt), Answered: aMinute(r.Answered, r.Seconds), Redirected: aMinute(r.Redirected, r.Seconds),
			Refused: aMinute(r.Refused, r.Seconds), Failed: aMinute(r.Failed, r.Seconds), Sent: size(r.Sent / max(r.Seconds, 1)),
			TypicalTime: within(t, 0.5), SlowTime: within(t, 0.95), FromCache: aMinute(r.Kept, r.Seconds),
		})
	}
	return out, nil
}

func aMinute(n, seconds int64) float64 { return float64(n) * 60 / float64(max(seconds, 1)) }

// times counts answers by how long they took, in edgeapi's steps.
type times [edgeapi.TimeKinds]int64

// slowest is what is said of answers that took longer than the last step's
// beginning, whose own times are not known.
const slowest = 10 * time.Second

// within returns how long the given share of the answers took at most. It is as
// if those in a step were spread evenly over it.
func within(t times, share float64) *durationpb.Duration {
	all := int64(0)
	for _, n := range t {
		all += n
	}
	if all == 0 {
		return nil
	}
	left, begin := share*float64(all), time.Duration(0)
	for i, limit := range append(limits(), slowest) {
		if n := float64(t[i]); n > 0 && left <= n {
			return durationpb.New((begin + time.Duration(left/n*float64(limit-begin))).Round(time.Millisecond))
		} else {
			left -= n
		}
		begin = limit
	}
	return durationpb.New(slowest)
}

func limits() []time.Duration {
	l := edgeapi.TimeLimits()
	return l[:]
}
