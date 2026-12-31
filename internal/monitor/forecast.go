// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"cmp"
	"context"
	"iter"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// aDay is one of 24 hours. lookBack is how far back a forecast looks, and lookAhead how far ahead: what is later than that,
	// nobody knows, and there is time.
	aDay                = 24 * time.Hour
	lookBack, lookAhead = 14, 14
	// leastDays is how many days have to be known.
	leastDays = 7
)

// dayUse is how much of a disk, or of a project's space, was used on a day; days counts back from today.
type dayUse struct {
	ago  int
	used int64
}

// growth is how much more is used each day, in bytes, if it goes on as it did. It is 0 if it does not grow,
// or if that is no habit: one large upload, or a move that brought much, says nothing of tomorrow. So it takes
// the middle one of the slopes between all pairs of days, over two weeks and over the last one, and of these
// the lower. And on at least half of the days there has to be more than on the day before.
func growth(days []dayUse) int64 {
	days = slices.Clone(days)
	slices.SortFunc(days, func(a, b dayUse) int { return b.ago - a.ago })
	if len(days) < leastDays {
		return 0
	}
	more := 0
	for i := 1; i < len(days); i++ {
		if days[i].used > days[i-1].used {
			more++
		}
	}
	if 2*more < len(days)-1 {
		return 0
	}
	last := slices.DeleteFunc(slices.Clone(days), func(d dayUse) bool { return d.ago > 7 })
	return max(0, min(slope(days), slope(last)))
}

// slope is the middle one of those between all pairs of days.
func slope(days []dayUse) int64 {
	var all []int64
	for i, a := range days {
		for _, b := range days[i+1:] {
			all = append(all, (b.used-a.used)/int64(a.ago-b.ago))
		}
	}
	if len(all) == 0 {
		return 0
	}
	slices.Sort(all)
	return all[len(all)/2]
}

// fullAt is when something of a size is full, if each day brings so much more. It is false if that is further
// away than anybody can say, or if it is full already.
func fullAt(size, used, eachDay int64, now time.Time) (time.Time, bool) {
	left := size - used
	if eachDay <= 0 || left <= 0 || left/eachDay > lookAhead {
		return time.Time{}, false
	}
	return now.Add(time.Duration(float64(left) / float64(eachDay) * float64(aDay))), true
}

const (
	// forecastFor is how long a forecast is believed. It is about days, and is asked for with each page.
	forecastFor = 10 * time.Minute
	// mostGrowing is how many projects are named that grew.
	mostGrowing = 10
)

// Filling is a disk, or a project's space, that is full within two weeks if it goes on as it did.
type Filling struct {
	NodeID uuid.UUID
	Server string
	// Path is where the disk is mounted; empty for a project.
	Path string
	// Project is set for a project, with its customer unless it is the host's own.
	Project    uuid.UUID
	Name       string
	CustomerID *uuid.UUID
	Size, Used int64
	EachDay    int64
	FullAt     time.Time
}

// forecasts keeps the last answer for a while.
type forecasts struct {
	mu   sync.Mutex
	list []Filling
	at   time.Time
}

// daysBack are this hour, or the last one that is over, on each of the last days: an hour is known once it
// has begun to be added up.
func daysBack(now time.Time) []time.Time {
	last := now.UTC().Truncate(time.Hour).Add(-time.Hour)
	out := make([]time.Time, lookBack+1)
	for i := range out {
		out[i] = last.Add(-time.Duration(i) * aDay)
	}
	return out
}

func ago(now, at time.Time) int { return int(daysBack(now)[0].Sub(at) / aDay) }

// FillingUp returns the disks and the projects that are full within two weeks if it goes on as in the last
// two. Those that are full by a tenth less than all of it have an alert, and are here besides.
func (s *Service) FillingUp(ctx context.Context) ([]Filling, error) {
	s.filling.mu.Lock()
	defer s.filling.mu.Unlock()
	now := s.cfg.Now()
	if !s.filling.at.IsZero() && now.Sub(s.filling.at) < forecastFor && !now.Before(s.filling.at) {
		return s.filling.list, nil
	}
	q, hours := s.store.Queries(), daysBack(now)
	servers, err := q.ServerDiskDays(ctx, hours)
	if err != nil {
		return nil, err
	}
	var out []Filling
	type mount struct {
		node uuid.UUID
		path string
	}
	disks, days, order := map[mount]Filling{}, map[mount][]dayUse{}, []mount{}
	for _, r := range servers {
		list, err := decode[disk](r.Disks)
		if err != nil {
			return nil, err
		}
		for _, d := range list {
			at := mount{r.NodeID, d.Path}
			if _, ok := disks[at]; !ok {
				order = append(order, at)
			}
			disks[at] = Filling{NodeID: r.NodeID, Server: r.Name, Path: d.Path, Size: int64(d.Size), Used: int64(d.Used)} //nolint:gosec // no disk is that large
			days[at] = append(days[at], dayUse{ago(now, r.At), int64(d.Used)})                                            //nolint:gosec // no disk is that large
		}
	}
	for _, at := range order {
		f := disks[at]
		f.EachDay = growth(days[at])
		var ok bool
		if f.FullAt, ok = fullAt(f.Size, f.Used, f.EachDay, now); ok {
			out = append(out, f)
		}
	}
	projects, err := q.ProjectDiskDays(ctx, db.ProjectDiskDaysParams{Hours: hours})
	if err != nil {
		return nil, err
	}
	for all := range byProject(projects) {
		last := all[len(all)-1]
		if last.DiskBytes <= 0 {
			continue
		}
		f := Filling{NodeID: last.NodeID, Project: last.ID, Name: last.Name, CustomerID: last.CustomerID, Size: last.DiskBytes, Used: last.DiskUsed, EachDay: growth(usesOf(all, now))}
		var ok bool
		if f.FullAt, ok = fullAt(f.Size, f.Used, f.EachDay, now); ok {
			out = append(out, f)
		}
	}
	s.filling.list, s.filling.at = out, now
	return out, nil
}

// byProject has the days of one project after the other.
func byProject(rows []db.ProjectDiskDaysRow) iter.Seq[[]db.ProjectDiskDaysRow] {
	return func(yield func([]db.ProjectDiskDaysRow) bool) {
		for len(rows) > 0 {
			n := 1
			for n < len(rows) && rows[n].ID == rows[0].ID {
				n++
			}
			if !yield(rows[:n]) {
				return
			}
			rows = rows[n:]
		}
	}
}

func usesOf(rows []db.ProjectDiskDaysRow, now time.Time) []dayUse {
	out := make([]dayUse, len(rows))
	for i, r := range rows {
		out[i] = dayUse{ago(now, r.At), r.DiskUsed}
	}
	return out
}

// ForecastDisk says how one disk fills up, and who fills it.
func (s *Service) ForecastDisk(ctx context.Context, req *monitorv1.ForecastDiskRequest) (*monitorv1.ForecastDiskResponse, error) {
	id, err := uuid.Parse(req.GetNodeId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	q, now := s.store.Queries(), s.cfg.Now()
	hours := daysBack(now)
	rows, err := q.ServerDiskDays(ctx, hours)
	if err != nil {
		return nil, s.fail(ctx, "read how disks filled up", err)
	}
	out := &monitorv1.ForecastDiskResponse{}
	var days []dayUse
	// Projects are where /home is: on the disk whose path is the longest of those above it.
	home := ""
	for _, r := range rows {
		if r.NodeID != id {
			continue
		}
		list, err := decode[disk](r.Disks)
		if err != nil {
			return nil, s.fail(ctx, "read a server's disks", err)
		}
		for _, d := range list {
			if (d.Path == "/" || d.Path == "/home") && len(d.Path) > len(home) {
				home = d.Path
			}
			if d.Path != req.GetPath() {
				continue
			}
			out.SizeBytes, out.UsedBytes = d.Size, d.Used
			out.Days = append(out.Days, &monitorv1.DiskDay{At: timestamppb.New(r.At), UsedBytes: d.Used})
			days = append(days, dayUse{ago(now, r.At), int64(d.Used)}) //nolint:gosec // no disk is that large
		}
	}
	if len(days) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, "nothing is known of this disk")
	}
	each := growth(days)
	out.BytesEachDay = size(each)
	if at, ok := fullAt(int64(out.GetSizeBytes()), int64(out.GetUsedBytes()), each, now); ok { //nolint:gosec // no disk is that large
		out.FullAt = timestamppb.New(at)
	}
	if req.GetPath() != home {
		return out, nil
	}
	projects, err := q.ProjectDiskDays(ctx, db.ProjectDiskDaysParams{NodeID: &id, Hours: hours})
	if err != nil {
		return nil, s.fail(ctx, "read how projects grew", err)
	}
	for all := range byProject(projects) {
		first, last := all[0], all[len(all)-1]
		if last.DiskUsed <= first.DiskUsed {
			continue
		}
		p := &monitorv1.GrowingProject{
			AccountId: last.ID.String(), Project: last.Name, CustomerName: last.CustomerName, UsedBytes: size(last.DiskUsed), LimitBytes: size(last.DiskBytes), GrewBytes: size(last.DiskUsed - first.DiskUsed),
		}
		if last.CustomerID != nil {
			p.CustomerId = last.CustomerID.String()
		}
		out.Projects = append(out.Projects, p)
	}
	slices.SortStableFunc(out.Projects, func(a, b *monitorv1.GrowingProject) int { return cmp.Compare(b.GetGrewBytes(), a.GetGrewBytes()) })
	out.Projects = out.GetProjects()[:min(len(out.GetProjects()), mostGrowing)]
	if s.cfg.BackupsHere != nil {
		took, err := s.cfg.BackupsHere(ctx, q, id)
		if err != nil {
			return nil, s.fail(ctx, "see where backups go", err)
		}
		out.BackupsBytes = size(took)
	}
	return out, nil
}
