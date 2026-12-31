// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestGrowth(t *testing.T) {
	// use is how much was used on each day, the last one today.
	use := func(n int, of func(day int) int64) []dayUse {
		var out []dayUse
		for i := range n {
			out = append(out, dayUse{ago: n - 1 - i, used: of(i)})
		}
		return out
	}
	for name, c := range map[string]struct {
		days []dayUse
		want int64
	}{
		"nothing is known":        {nil, 0},
		"six days are too few":    {use(6, func(d int) int64 { return int64(d) * 10 }), 0},
		"the same each day":       {use(15, func(d int) int64 { return 500 + int64(d)*10 }), 10},
		"it does not grow":        {use(15, func(int) int64 { return 500 }), 0},
		"it shrinks":              {use(15, func(d int) int64 { return 500 - int64(d) }), 0},
		"one move brought much":   {use(15, func(d int) int64 { return 500 + 400*int64(d/10) }), 0},
		"it is over since a week": {use(15, func(d int) int64 { return 500 + 50*int64(min(d, 7)) }), 0},
		"up and down":             {use(15, func(d int) int64 { return 500 + 100*int64(d%2) }), 0},
		"it began five days ago":  {use(15, func(d int) int64 { return 500 + 70*int64(max(0, d-9)) }), 0},
		// Less than it is by a little: it is full later than it says, and never sooner by much.
		"with a night of cleaning": {use(15, func(d int) int64 {
			u := 500 + 20*int64(d)
			if d >= 6 {
				u -= 60
			}
			return u
		}), 15},
	} {
		if got := growth(c.days); got != c.want {
			t.Errorf("%s: %d each day, not %d", name, got, c.want)
		}
	}
	// A day that was not measured does no harm.
	days := use(15, func(d int) int64 { return 500 + int64(d)*10 })
	if got := growth(append(days[:4:4], days[7:]...)); got != 10 {
		t.Errorf("with three days missing: %d", got)
	}
}

func TestFullAt(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		size, used, eachDay int64
		want                string
	}{
		{960, 845, 12, "2027-01-08"},
		{100, 90, 1, "2027-01-09"},
		{100, 90, 0, ""},
		{100, 100, 5, ""}, // the alert says so
		{1000, 100, 5, ""},
		{1000, 100, -5, ""},
	} {
		at, ok := fullAt(c.size, c.used, c.eachDay, now)
		got := ""
		if ok {
			got = at.Format(time.DateOnly)
		}
		if got != c.want {
			t.Errorf("%d of %d, %d more each day: %q, not %q", c.used, c.size, c.eachDay, got, c.want)
		}
	}
}

// fill writes how much was used at this hour on each of the last days, up to the last hour that is over.
func (h *harness) fill(node uuid.UUID, days int, disks func(day int) string) {
	h.Helper()
	for i, at := range daysBack(h.now)[:days] {
		h.exec(`INSERT INTO server_samples (node_id, minutes, at, seconds, cpu, cpu_waiting, cpu_stolen, load, memory_used, memory_total, swap_used, swap_total,
			disk_read, disk_written, network_received, network_sent, memory_kills, disks, services) VALUES ($1, 60, $2, 3600, 0, 0, 0, 0, 1, 1, 0, 0, 0, 0, 0, 0, 0, $3, '[]')`, node, at, disks(days-1-i))
	}
}

func (h *harness) grow(project uuid.UUID, days int, used func(day int) int64) {
	h.Helper()
	for i, at := range daysBack(h.now)[:days] {
		h.exec(`INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written, slowed, programs_ended, programs_refused,
			visitors_refused, connections_full, connections_refused, network_sent, disk_used, disk_limit, files, files_limit, recipients_refused)
			VALUES ($1, 60, $2, 3600, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, $3, 0, 1, 0, 0)`, project, at, used(days-1-i))
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.Helper()
	if _, err := h.st.Pool().Exec(bg, sql, args...); err != nil {
		h.Fatal(err)
	}
}

func TestFillingUp(t *testing.T) {
	h := newHarness(t)
	fra, ber := h.node("fra-2"), h.node("ber-1")
	h.fill(fra, 15, func(d int) string {
		return fmt.Sprintf(`[{"path": "/", "size": 960, "used": %d}, {"path": "/backup", "size": 4000, "used": 100}]`, 677+12*d)
	})
	h.fill(ber, 15, func(int) string { return `[{"path": "/", "size": 960, "used": 900}]` })
	shop, blog := h.project("shop", fra), h.project("blog", fra)
	h.exec("UPDATE hosting_accounts SET disk_bytes = 500 WHERE id = $1", shop)
	h.grow(shop, 15, func(d int) int64 { return 300 + 10*int64(d) })
	h.grow(blog, 15, func(d int) int64 { return 100 + int64(d) }) // it may have as much as it likes

	all, err := h.svc.FillingUp(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Server != "fra-2" || all[0].Path != "/" || all[0].EachDay != 12 || all[0].FullAt.Format(time.DateOnly) != "2027-01-03" {
		t.Fatalf("what fills up: %+v", all)
	}
	if p := all[1]; p.Name != "shop" || p.Project != shop || p.Used != 440 || p.Size != 500 || p.FullAt.Format(time.DateOnly) != "2026-12-30" {
		t.Errorf("the project: %+v", p)
	}
	// It is asked for with every page, and worked out only now and then.
	h.exec("DELETE FROM project_samples")
	if again, err := h.svc.FillingUp(bg); err != nil || len(again) != 2 {
		t.Errorf("a moment later: %+v, %v", again, err)
	}
	h.now = h.now.Add(forecastFor)
	if later, err := h.svc.FillingUp(bg); err != nil || len(later) != 1 {
		t.Errorf("ten minutes later: %+v, %v", later, err)
	}
}

func TestForecastDisk(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.BackupsHere = func(context.Context, *db.Queries, uuid.UUID) (int64, error) { return 220, nil }
	fra := h.node("fra-2")
	h.fill(fra, 15, func(d int) string {
		return fmt.Sprintf(`[{"path": "/", "size": 960, "used": %d}, {"path": "/backup", "size": 4000, "used": 100}]`, 677+12*d)
	})
	for i := range 12 {
		h.grow(h.project(fmt.Sprintf("p%02d", i), fra), 15, func(d int) int64 { return 100 + int64(d*i) })
	}
	ask := func(path string) *monitorv1.ForecastDiskResponse {
		t.Helper()
		out, err := h.svc.ForecastDisk(bg, &monitorv1.ForecastDiskRequest{NodeId: fra.String(), Path: path})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := ask("/")
	if len(out.GetDays()) != 15 || out.GetDays()[0].GetUsedBytes() != 677 || out.GetUsedBytes() != 845 || out.GetSizeBytes() != 960 || out.GetBytesEachDay() != 12 || out.GetFullAt().AsTime().Format(time.DateOnly) != "2027-01-03" || out.GetBackupsBytes() != 220 {
		t.Errorf("the disk: %v", out)
	}
	if len(out.GetProjects()) != 10 || out.GetProjects()[0].GetProject() != "p11" || out.GetProjects()[0].GetGrewBytes() != 154 || out.GetProjects()[9].GetProject() != "p02" {
		t.Errorf("who grew: %v", out.GetProjects())
	}
	// No project is on the other one.
	if out := ask("/backup"); out.GetFullAt() != nil || out.GetBytesEachDay() != 0 || len(out.GetProjects()) != 0 || out.GetBackupsBytes() != 0 {
		t.Errorf("the disk for backups: %v", out)
	}
	if _, err := h.svc.ForecastDisk(bg, &monitorv1.ForecastDiskRequest{NodeId: fra.String(), Path: "/srv"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a disk that is not there: %v", err)
	}
}
