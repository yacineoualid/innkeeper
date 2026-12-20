// SPDX-License-Identifier: AGPL-3.0-only

package process

import (
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"
)

var base = time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC) // a Friday, far from a summer-time change

func TestScheduleTimerLines(t *testing.T) {
	for spec, want := range map[string][]string{
		"*/15 * * * *":               {"*-*-* *:0,15,30,45:00 UTC"},
		"30 2 * * 1-5":               {"Mon..Fri *-*-* 2:30:00 UTC"},
		"0 0 1 * *":                  {"*-*-1 0:0:00 UTC"},
		"0 3 * * 0":                  {"Sun *-*-* 3:0:00 UTC"},
		"0 3 * * 7":                  {"Sun *-*-* 3:0:00 UTC"},
		"5 4 * * *":                  {"*-*-* 4:5:00 UTC"},
		"0 0 13 * 5":                 {"*-*-13 0:0:00 UTC", "Fri *-*-* 0:0:00 UTC"},
		"0 9-17/2 * jan,jun mon,wed": {"Mon,Wed *-1,6-* 9,11,13,15,17:0:00 UTC"},
		"0 0 */2 * *":                {"*-*-1,3,5,7,9,11,13,15,17,19,21,23,25,27,29,31 0:0:00 UTC"},
		"@daily":                     {"*-*-* 0:0:00 UTC"},
		"@hourly":                    {"*-*-* *:0:00 UTC"},
		"0 12 * * sat,sun":           {"Sun,Sat *-*-* 12:0:00 UTC"},
	} {
		s, err := ParseSchedule(spec, "")
		if err != nil {
			t.Errorf("%s: %v", spec, err)
			continue
		}
		if got := s.TimerLines(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", spec, got, want)
		}
	}
	s, err := ParseSchedule("30 2 * * *", "Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.TimerLines(); !slices.Equal(got, []string{"*-*-* 2:30:00 Europe/Paris"}) {
		t.Errorf("in Paris: %q", got)
	}
}

func TestScheduleNext(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.DateTime, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for spec, want := range map[string][]string{
		"*/15 * * * *": {"2027-01-15 12:15:00", "2027-01-15 12:30:00", "2027-01-15 12:45:00"},
		"30 2 * * 1-5": {"2027-01-18 02:30:00", "2027-01-19 02:30:00", "2027-01-20 02:30:00"},
		// The 13th or a Friday: Friday the 22nd comes before the 13th.
		"0 0 13 * 5": {"2027-01-22 00:00:00", "2027-01-29 00:00:00", "2027-02-05 00:00:00"},
		// A leap day: the next within the five years searched.
		"0 0 29 2 *": {"2028-02-29 00:00:00"},
	} {
		s, err := ParseSchedule(spec, "")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range s.Next(base, len(want)) {
			got = append(got, n.UTC().Format(time.DateTime))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", spec, got, want)
		}
	}
	// In a time zone, at its local time.
	s, err := ParseSchedule("30 2 * * *", "Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Next(base, 1); len(got) != 1 || !got[0].Equal(at("2027-01-16 01:30:00")) {
		t.Errorf("in Paris: %v", got)
	}
}

func TestScheduleRefuses(t *testing.T) {
	for spec, zone := range map[string]string{
		"":             "",
		"* * * *":      "",
		"* * * * * *":  "",
		"60 * * * *":   "",
		"* 24 * * *":   "",
		"* * 0 * *":    "",
		"* * * 13 *":   "",
		"* * * * 8":    "",
		"5-1 * * * *":  "",
		"*/0 * * * *":  "",
		"a * * * *":    "",
		"1,,2 * * * *": "",
		"@reboot":      "",
		"@often":       "",
		"0 0 31 2 *":   "", // never runs
		"0 0 * * *":    "Mars/Olympus",
		"0 0 * * * ":   "Local",
	} {
		if _, err := ParseSchedule(spec, zone); err == nil {
			t.Errorf("%q in %q was accepted", spec, zone)
		}
	}
}

// TestScheduleMatchesSystemd checks the timer lines against systemd's own
// reading of them, where systemd-analyze is installed: the timer must run
// when cron would.
func TestScheduleMatchesSystemd(t *testing.T) {
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("no systemd-analyze")
	}
	const runs = 8
	elapse := regexp.MustCompile(`(?:Next elapse|Iteration #\d+): \w+ (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) UTC`)
	for _, c := range []struct{ spec, zone string }{
		{"*/15 * * * *", ""},
		{"30 2 * * 1-5", ""},
		{"0 0 1 * *", ""},
		{"0 3 * * 0", ""},
		{"0 0 13 * 5", ""},
		{"0 9-17/2 * jan,jun mon,wed", ""},
		{"0 0 */2 * *", ""},
		{"10 4 1-7 * 1", ""},
		{"30 2 * * *", "Europe/Paris"},
		{"0 */6 * * *", "America/New_York"},
	} {
		s, err := ParseSchedule(c.spec, c.zone)
		if err != nil {
			t.Fatal(err)
		}
		var fromSystemd []string
		for _, line := range s.TimerLines() {
			cmd := exec.Command(analyze, "calendar", "--iterations="+strconv.Itoa(runs),
				"--base-time=@"+strconv.FormatInt(base.Unix(), 10), line)
			cmd.Env = []string{"TZ=UTC", "LANG=C"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s: systemd-analyze %q: %v\n%s", c.spec, line, err, out)
			}
			for _, m := range elapse.FindAllStringSubmatch(string(out), -1) {
				fromSystemd = append(fromSystemd, m[1])
			}
		}
		slices.Sort(fromSystemd)
		fromSystemd = slices.Compact(fromSystemd)[:runs]
		var ours []string
		for _, n := range s.Next(base, runs) {
			ours = append(ours, n.UTC().Format(time.DateTime))
		}
		if !slices.Equal(ours, fromSystemd) {
			t.Errorf("%s in %q: ours %q, systemd's %q (lines %q)", c.spec, c.zone, ours, fromSystemd, s.TimerLines())
		}
	}
}
