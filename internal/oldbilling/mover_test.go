// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/hosttest"
)

// TestMover has hosts of several days move with everything. The exit check makes up the one of its day (docs/testing.md), and counts on it that
// nobody has to decide anything there but for the one client whose account is nowhere.
func TestMover(t *testing.T) {
	for n := range 4 {
		day := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n*17)
		t.Run(day.Format(time.DateOnly), func(t *testing.T) {
			t.Parallel()
			m, err := hosttest.New(day, 200)
			if err != nil {
				t.Fatal(err)
			}
			h := moves(t)
			h.now = day.Add(18 * time.Hour)
			h.world(m.Books)
			// This account is somebody else's.
			for _, s := range m.Books.Services {
				if s.Client == m.Wrong.Lost {
					h.exec(`UPDATE hosting_accounts SET name = 'other' WHERE name = $1`, s.User)
					h.exec(`UPDATE site_domains SET name = 'other.example' WHERE name = $1`, s.Domain)
				}
			}
			h.upload(h.dump(m.Books))
			h.decides(m.Books)
			var open []int64
			for _, c := range h.result().Clients {
				if c.Open == 0 {
					continue
				}
				open = append(open, c.Number)
				for _, x := range c.Things {
					if x.Word == Decide && c.Number != int64(m.Wrong.Lost) {
						t.Logf("client %d, %s %d: %s", c.Number, x.What, x.Number, x.Text)
					}
				}
			}
			if len(open) != 1 || open[0] != int64(m.Wrong.Lost) {
				t.Errorf("clients %v wait for the host, want only %d", open, m.Wrong.Lost)
			}
		})
	}
}
