// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Job is a scheduled job to make.
type Job struct {
	Name     string
	Schedule string
	TimeZone string
	Command  string
	// PHP is the version of the program php in it; empty for a job without.
	PHP string
}

// phpPrograms are where cPanel, CloudLinux and the distributions have PHP's
// program, and php alone.
var phpPrograms = regexp.MustCompile(`(^|[\s;&|(])(?:/opt/cpanel/ea-php([0-9]{2})/root/usr/bin/php|/opt/alt/php([0-9]{2})/usr/bin/php|/usr/(?:local/)?bin/ea-php([0-9]{2})|ea-php([0-9]{2})|/usr/(?:local/)?bin/(?:php|php-cli|lsphp)|php)(\s|$)`)

var assignment = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)

// jobs reads the crontab.
func (p *maker) jobs() {
	zoneName := cmp.Or(p.choices.TimeZone, "UTC")
	taken, before := p.f.Had.jobNames()
	number := 0
	for l := range strings.SplitSeq(p.c.Cron, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if m := assignment.FindStringSubmatch(l); m != nil {
			value := strings.Trim(m[2], `"'`)
			switch {
			case m[1] == "CRON_TZ" || m[1] == "TZ":
				zoneName = value
			case m[1] == "SHELL" || m[1] == "PATH" || m[1] == "HOME" || m[1] == "MAILTO" && value == "":
			case m[1] == "MAILTO":
				p.line(Jobs, Stays, m[1], "What the jobs print was sent by email. Here it is in the journal of each job.")
			default:
				p.line(Jobs, Stays, m[1], "A variable for the jobs. Add it to the project's environment.")
			}
			continue
		}
		number++
		schedule, command := split(l)
		label := fmt.Sprintf("Job %d", number)
		if command == "" {
			p.line(Jobs, Stays, label, "Its line cannot be read: %s", shown(l))
			continue
		}
		if _, err := process.ParseSchedule(schedule, zoneName); err != nil {
			p.line(Jobs, Stays, label, "%v. It is: %s", err, shown(l))
			continue
		}
		if strings.Contains(command, "/usr/local/cpanel/") || strings.Contains(command, "/scripts/") && strings.HasPrefix(command, "/scripts/") {
			p.line(Jobs, Stays, label, "It runs a program of cPanel's: %s", shown(command))
			continue
		}
		j := Job{Schedule: schedule, TimeZone: zoneName}
		j.Command, j.PHP = p.command(command)
		if err := process.CheckCommand("the command", j.Command); err != nil {
			p.line(Jobs, Stays, label, "%v", err)
			continue
		}
		if len(p.Jobs) >= process.MaxPerProject {
			p.line(Jobs, Stays, label, "A project can have %d jobs, apps and workers.", process.MaxPerProject)
			continue
		}
		if same := before[j.Same()]; len(same) > 0 {
			j.Name, before[j.Same()] = same[0], same[1:]
		} else {
			j.Name = jobName(j.Command, taken)
		}
		taken[j.Name] = true
		p.Jobs = append(p.Jobs, j)
		word, with := Comes, ""
		if j.Command != command {
			word = Changes
		}
		if j.PHP != "" {
			with = ", with PHP " + j.PHP
		}
		p.line(Jobs, word, j.Name, "At %s (%s)%s: %s", j.Schedule, j.TimeZone, with, shown(j.Command))
	}
	if len(p.Jobs) > 0 {
		p.line(Jobs, Comes, "start", "All jobs are stopped until you press Go live. Their times are read in the time zone %s: archives do not say that of the old server.", cmp.Or(p.choices.TimeZone, "UTC"))
	}
}

// split parts a line of a crontab into its times and the command. In a command,
// \% stands for %, and % alone ends it: the rest would be its input.
func split(l string) (schedule, command string) {
	n := 5
	if strings.HasPrefix(l, "@") {
		n = 1
	}
	rest := l
	var times []string
	for range n {
		rest = strings.TrimLeft(rest, " \t")
		i := strings.IndexAny(rest, " \t")
		if i < 0 {
			return "", ""
		}
		times = append(times, rest[:i])
		rest = rest[i:]
	}
	var b strings.Builder
	rest = strings.TrimSpace(rest)
	for i := 0; i < len(rest); i++ {
		if rest[i] == '\\' && i+1 < len(rest) && rest[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		if rest[i] == '%' {
			break
		}
		b.WriteByte(rest[i])
	}
	return strings.Join(times, " "), strings.TrimSpace(b.String())
}

// command changes the paths of PHP's program, and returns the version that it
// needs.
func (p *maker) command(c string) (string, string) {
	m := phpPrograms.FindStringSubmatch(c)
	if m == nil {
		return c, ""
	}
	version := ""
	if digits := cmp.Or(m[2], m[3], m[4], m[5]); digits != "" {
		version, _, _ = phpVersion("ea-php" + digits)
	} else if len(p.Sites) > 0 {
		version = p.Sites[0].PHP // the account's own
	}
	return phpPrograms.ReplaceAllString(c, "${1}php${6}"), cmp.Or(version, site.DefaultPHPVersion)
}

var notInName = regexp.MustCompile(`[^a-z0-9]+`)

// jobName makes a name of the script or address in a command.
func jobName(command string, taken map[string]bool) string {
	name := ""
	for w := range strings.FieldsSeq(command) {
		w = strings.Trim(w, `"'`)
		if strings.HasPrefix(w, "-") || strings.HasPrefix(w, ">") {
			continue
		}
		base := path.Base(strings.SplitN(w, "?", 2)[0])
		if ext := path.Ext(base); ext == ".php" || ext == ".sh" || ext == ".pl" || ext == ".py" || base == "artisan" || strings.Contains(w, "://") {
			name = strings.TrimSuffix(base, ext)
			break
		}
	}
	name = strings.Trim(notInName.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(name) < 2 || name[0] < 'a' {
		name = strings.TrimSuffix("job-"+name, "-")
	}
	for n := 1; ; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf("-%d", n)
		}
		try := strings.TrimRight(name[:min(len(name), 32-len(end))], "-") + end
		if !taken[try] || n > 10000 {
			return try
		}
	}
}

// shown is a part of a line, as people are to read it. It may have a password:
// the list is for those who will see the job in the project, too.
func shown(s string) string {
	const most = 200
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}
