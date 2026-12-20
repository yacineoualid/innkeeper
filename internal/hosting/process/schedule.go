// SPDX-License-Identifier: AGPL-3.0-only

package process

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	// Time zones work on a system without tzdata.
	_ "time/tzdata"
)

// A scheduled job's schedule is cron's five fields (ADR-0025, Q5), which
// become the lines of a systemd timer. When both the day of the month and
// the day of the week are set, cron runs on either, and a timer line on
// both: the timer then gets one line for each (the ADR's lab).

// Schedule is a parsed cron schedule in a time zone.
type Schedule struct {
	minutes, hours, days, months, weekdays uint64
	// dayAny and weekdayAny: the field began with "*", which cron reads as
	// unrestricted when it decides between "and" and "or".
	dayAny, weekdayAny bool
	zone               string
	loc                *time.Location
}

// field is one of cron's five fields.
type field struct {
	name     string
	min, max int
	names    []string // names from min, such as jan for 1
}

var fields = [5]field{
	{name: "minute", min: 0, max: 59},
	{name: "hour", min: 0, max: 23},
	{name: "day of the month", min: 1, max: 31},
	{name: "month", min: 1, max: 12, names: []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{name: "day of the week", min: 0, max: 7, names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

// searchYears is how far ahead a schedule must run at least once.
const searchYears = 5

// ParseSchedule reads cron's five fields, or a macro such as @daily, in a
// time zone: an IANA name such as Europe/Paris, or "" for UTC.
func ParseSchedule(spec, zone string) (*Schedule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("enter a schedule, such as */15 * * * *")
	}
	if strings.HasPrefix(spec, "@") {
		m, ok := macros[strings.ToLower(spec)]
		if !ok {
			if strings.EqualFold(spec, "@reboot") {
				return nil, errors.New("@reboot is not a schedule: use a worker for what runs from the start")
			}
			return nil, fmt.Errorf("%s is not a schedule: use @hourly, @daily, @weekly, @monthly or @yearly", spec)
		}
		spec = m
	}
	parts := strings.Fields(spec)
	if len(parts) != 5 {
		return nil, fmt.Errorf("a schedule has five fields: minute, hour, day of the month, month and day of the week; this has %d", len(parts))
	}
	s := &Schedule{dayAny: strings.HasPrefix(parts[2], "*"), weekdayAny: strings.HasPrefix(parts[4], "*")}
	sets := []*uint64{&s.minutes, &s.hours, &s.days, &s.months, &s.weekdays}
	for i, p := range parts {
		set, err := parseField(p, fields[i])
		if err != nil {
			return nil, err
		}
		*sets[i] = set
	}
	// Sunday is 0 or 7.
	if s.weekdays&(1<<7) != 0 {
		s.weekdays = s.weekdays&^(1<<7) | 1
	}
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" || strings.HasPrefix(zone, "/") {
		return nil, fmt.Errorf("%q is not a time zone: use a name such as Europe/Paris, or UTC", zone)
	}
	s.zone, s.loc = zone, loc
	if len(s.Next(time.Now(), 1)) == 0 {
		return nil, fmt.Errorf("this schedule never runs within %d years", searchYears)
	}
	return s, nil
}

// parseField reads one field: *, a value, a range, any of these with a
// step, or a list of them.
func parseField(text string, f field) (uint64, error) {
	var set uint64
	for item := range strings.SplitSeq(text, ",") {
		bad := func(why string) error {
			return fmt.Errorf("the %s field %q: %s", f.name, text, why)
		}
		rng, stepText, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 || n > f.max+1 {
				return 0, bad("the step after / must be a number from 1")
			}
			step = n
		}
		lo, hi := f.min, f.max
		if f.name == "day of the week" {
			hi = 6 // "*" means the seven days once
		}
		switch rng {
		case "*":
		case "":
			return 0, bad("a value is missing")
		default:
			a, b, isRange := strings.Cut(rng, "-")
			var err error
			if lo, err = value(a, f); err != nil {
				return 0, bad(err.Error())
			}
			hi = lo
			if isRange {
				if hi, err = value(b, f); err != nil {
					return 0, bad(err.Error())
				}
				if hi < lo {
					return 0, bad("a range must go up, such as 1-5")
				}
			} else if hasStep {
				// cron reads "a/n" as from a to the end, every n.
				hi = f.max
				if f.name == "day of the week" {
					hi = 6
				}
			}
		}
		for v := lo; v <= hi; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

// value reads a number or a name within a field's bounds.
func value(text string, f field) (int, error) {
	if i := slices.Index(f.names, strings.ToLower(text)); i >= 0 {
		return f.min + i, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", text)
	}
	if n < f.min || n > f.max {
		return 0, fmt.Errorf("%d is out of %d to %d", n, f.min, f.max)
	}
	return n, nil
}

// TimerLines returns the systemd timer lines (OnCalendar=) of the schedule.
func (s *Schedule) TimerLines() []string {
	clock := list(s.hours, 0, 23, nil) + ":" + list(s.minutes, 0, 59, nil) + ":00 " + s.zone
	month := list(s.months, 1, 12, nil)
	days := list(s.days, 1, 31, nil)
	week := list(s.weekdays, 0, 6, weekdayNames)
	switch {
	case !s.dayAny && !s.weekdayAny:
		// cron runs on either day: one line for each.
		return []string{"*-" + month + "-" + days + " " + clock, week + " *-" + month + "-* " + clock}
	case !s.weekdayAny:
		return []string{week + " *-" + month + "-* " + clock}
	default:
		return []string{"*-" + month + "-" + days + " " + clock}
	}
}

var weekdayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// list writes a set as systemd does: * for all of min to max, else values
// and ranges (a..b) separated by commas, with names if given.
func list(set uint64, lo, hi int, names []string) string {
	all := (uint64(1)<<(hi-lo+1) - 1) << lo
	if set&all == all {
		return "*"
	}
	name := func(v int) string {
		if names != nil {
			return names[v]
		}
		return strconv.Itoa(v)
	}
	var out []string
	for v := lo; v <= hi; v++ {
		if set&(1<<v) == 0 {
			continue
		}
		end := v
		for end+1 <= hi && set&(1<<(end+1)) != 0 {
			end++
		}
		switch {
		case end-v >= 2:
			out = append(out, name(v)+".."+name(end))
		case end == v+1:
			out = append(out, name(v), name(end))
		default:
			out = append(out, name(v))
		}
		v = end
	}
	return strings.Join(out, ",")
}

// Next returns the schedule's next n runs after t, searching five years
// ahead. A time that the clock skips (a summer-time change) is left out.
func (s *Schedule) Next(t time.Time, n int) []time.Time {
	var out []time.Time
	local := t.In(s.loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.loc)
	end := day.AddDate(searchYears, 0, 0)
	for ; day.Before(end) && len(out) < n; day = day.AddDate(0, 0, 1) {
		if !s.runsOn(day) {
			continue
		}
		for h := range 24 {
			if s.hours&(1<<h) == 0 {
				continue
			}
			for m := range 60 {
				if s.minutes&(1<<m) == 0 {
					continue
				}
				at := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, s.loc)
				if at.Hour() != h || at.Minute() != m || !at.After(t) {
					continue
				}
				out = append(out, at)
				if len(out) == n {
					return out
				}
			}
		}
	}
	return out
}

// runsOn reports whether the schedule runs on a day, with cron's rule: if
// both day fields are restricted, either may match.
func (s *Schedule) runsOn(day time.Time) bool {
	if s.months&(1<<int(day.Month())) == 0 {
		return false
	}
	byDay := s.days&(1<<day.Day()) != 0
	byWeek := s.weekdays&(1<<int(day.Weekday())) != 0
	if !s.dayAny && !s.weekdayAny {
		return byDay || byWeek
	}
	return byDay && byWeek
}
