// SPDX-License-Identifier: AGPL-3.0-only

// Package measure reads what a server and the slices of its projects do from
// the kernel's own accounts (ADR-0029, decision 2). It only reads files.
package measure

import (
	"bufio"
	"bytes"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Disk is how full a file system is.
type Disk struct {
	// Path is where it is mounted.
	Path string
	// Size and Used are bytes; what ordinary users cannot have counts as used.
	Size, Used uint64
	// Files is how many files and folders it can hold, 0 for no limit.
	Files, FilesUsed uint64
}

// Server is what a server did between two readings.
type Server struct {
	// CPU, Waiting and Stolen are shares of all processors' time.
	CPU, Waiting, Stolen  float64
	Load                  float64
	MemoryUsed, MemoryAll uint64
	SwapUsed, SwapAll     uint64
	DiskRead, DiskWritten uint64
	Received, Sent        uint64
	MemoryKills           uint64
	Disks                 []Disk
}

// Project is what the programs of a project did between two readings.
type Project struct {
	CPU                   time.Duration
	Memory                uint64
	Processes             uint64
	DiskRead, DiskWritten uint64
	// Slowed is for how long it had used up its share of the processor.
	Slowed time.Duration
	// Ended are programs that the kernel ended for want of memory, and Refused
	// those that could not start as there were too many.
	Ended, Refused uint64
}

// quotaPeriod is the time for which the kernel gives out shares of the processor:
// systemd's default for a slice.
const quotaPeriod = 100 * time.Millisecond

// Sample is what happened between two readings.
type Sample struct {
	Took   time.Duration
	Server Server
	// Projects are by the user IDs that were asked for. One without a slice
	// did nothing.
	Projects map[uint32]Project
}

// Meter measures a server, from one reading to the next.
type Meter struct {
	// Root is the root of the file system.
	Root fs.FS
	// Space returns how full the file system at a path is.
	Space func(path string) (Disk, error)

	last *reading
}

// reading holds the kernel's counters at a moment. They only go up, but for
// what goes away meanwhile.
type reading struct {
	at       time.Time
	cpu      []uint64
	disks    pair
	net      map[string]pair // by interface
	kills    uint64
	projects map[uint32]counters
}

// pair is two counters: read and written, or received and sent.
type pair [2]uint64

type counters struct {
	cpu  uint64 // microseconds
	disk pair
	// slowed are the periods in which the share was used up.
	slowed, ended, refused uint64
}

// Measure returns what happened since the last call, or false at the first one.
func (m *Meter) Measure(now time.Time, uids []uint32) (Sample, bool) {
	disks := m.wholeDisks()
	r := &reading{
		at: now, cpu: m.cpu(), disks: m.diskStats(disks), net: m.network(),
		kills: m.field("proc/vmstat", "oom_kill"), projects: map[uint32]counters{},
	}
	s := Sample{Projects: make(map[uint32]Project, len(uids))}
	for _, uid := range uids {
		dir := sliceDir(uid)
		cpu := m.fields(dir + "/cpu.stat")
		c := counters{
			cpu: cpu["usage_usec"], disk: m.ioStat(dir+"/io.stat", disks), slowed: cpu["nr_throttled"],
			ended: m.field(dir+"/memory.events", "oom_kill"), refused: m.field(dir+"/pids.events", "max"),
		}
		r.projects[uid] = c
		s.Projects[uid] = Project{
			Memory:    less(m.number(dir+"/memory.current"), m.field(dir+"/memory.stat", "inactive_file")),
			Processes: m.number(dir + "/pids.current"),
		}
	}
	last := m.last
	m.last = r
	if last == nil || !now.After(last.at) {
		return Sample{}, false
	}
	s.Took = now.Sub(last.at)
	for uid, p := range s.Projects {
		// One that is new here may have been on the server for long, as after it
		// joined again.
		old, ok := last.projects[uid]
		if !ok {
			delete(s.Projects, uid)
			continue
		}
		c := r.projects[uid]
		p.CPU = time.Duration(since(c.cpu, old.cpu)) * time.Microsecond //nolint:gosec // far from the limit
		p.DiskRead, p.DiskWritten = since(c.disk[0], old.disk[0]), since(c.disk[1], old.disk[1])
		p.Slowed = min(time.Duration(since(c.slowed, old.slowed))*quotaPeriod, s.Took) //nolint:gosec // far from the limit
		p.Ended, p.Refused = since(c.ended, old.ended), since(c.refused, old.refused)
		s.Projects[uid] = p
	}
	s.Server = m.now()
	s.Server.CPU, s.Server.Waiting, s.Server.Stolen = shares(last.cpu, r.cpu)
	s.Server.DiskRead, s.Server.DiskWritten = since(r.disks[0], last.disks[0]), since(r.disks[1], last.disks[1])
	for name, n := range r.net {
		// An interface that is new may have counted for long.
		if old, ok := last.net[name]; ok {
			s.Server.Received += since(n[0], old[0])
			s.Server.Sent += since(n[1], old[1])
		}
	}
	s.Server.MemoryKills = since(r.kills, last.kills)
	return s, true
}

// sliceDir is the control group of a project's slice.
func sliceDir(uid uint32) string {
	return "sys/fs/cgroup/user.slice/user-" + strconv.FormatUint(uint64(uid), 10) + ".slice"
}

// since is how much a counter went up. One that is lower than before began
// again at 0, as the slice of a project whose programs all ended does.
func since(n, last uint64) uint64 {
	if n < last {
		return n
	}
	return n - last
}

// less is a-b, or 0 if b is more.
func less(a, b uint64) uint64 { return a - min(a, b) }

// now returns what does not depend on the last reading.
func (m *Meter) now() Server {
	mem := m.fields("proc/meminfo")
	kb := func(name string) uint64 { return mem[name] * 1024 }
	s := Server{
		MemoryAll: kb("MemTotal:"), MemoryUsed: less(kb("MemTotal:"), kb("MemAvailable:")),
		SwapAll: kb("SwapTotal:"), SwapUsed: less(kb("SwapTotal:"), kb("SwapFree:")),
	}
	if f := strings.Fields(m.text("proc/loadavg")); len(f) > 0 {
		s.Load, _ = strconv.ParseFloat(f[0], 64)
	}
	s.Disks = m.space()
	return s
}

// The fields of the first line of /proc/stat (proc(5)).
const (
	cpuIdle   = 3
	cpuIOWait = 4
	cpuSteal  = 7
	cpuFields = 8 // the guests' time after them is in the first two as well
)

func (m *Meter) cpu() []uint64 {
	line, _, _ := strings.Cut(m.text("proc/stat"), "\n")
	f := strings.Fields(line)
	if len(f) < 1+cpuFields || f[0] != "cpu" {
		return nil
	}
	out := make([]uint64, cpuFields)
	for i := range out {
		out[i], _ = strconv.ParseUint(f[1+i], 10, 64)
	}
	return out
}

// shares returns which parts of the processors' time between two readings they
// were at work, waited for a disk, and were taken away.
func shares(last, now []uint64) (busy, waiting, stolen float64) {
	if len(last) != cpuFields || len(now) != cpuFields {
		return 0, 0, 0
	}
	var d [cpuFields]uint64
	all := uint64(0)
	for i := range d {
		// The time waited for a disk can go down a little (proc(5)).
		d[i] = less(now[i], last[i])
		all += d[i]
	}
	if all == 0 {
		return 0, 0, 0
	}
	of := func(n uint64) float64 { return float64(n) / float64(all) }
	return of(all - d[cpuIdle] - d[cpuIOWait] - d[cpuSteal]), of(d[cpuIOWait]), of(d[cpuSteal])
}

// wholeDisks returns the server's disks, by name and by number. Parts of them,
// and what lies on top of them such as LVM, would count twice.
func (m *Meter) wholeDisks() map[string]bool {
	out := map[string]bool{}
	entries, _ := fs.ReadDir(m.Root, "sys/block")
	for _, e := range entries {
		dir := "sys/block/" + e.Name()
		if _, err := fs.Stat(m.Root, dir+"/device"); err == nil {
			out[e.Name()] = true
			out[strings.TrimSpace(m.text(dir+"/dev"))] = true
		}
	}
	return out
}

// sector is the unit of /proc/diskstats, whatever the disk's own is.
const sector = 512

func (m *Meter) diskStats(disks map[string]bool) pair {
	var out pair
	for line := range strings.Lines(m.text("proc/diskstats")) {
		f := strings.Fields(line)
		if len(f) < 10 || !disks[f[2]] {
			continue
		}
		read, _ := strconv.ParseUint(f[5], 10, 64)
		written, _ := strconv.ParseUint(f[9], 10, 64)
		out[0] += read * sector
		out[1] += written * sector
	}
	return out
}

// ioStat reads a control group's io.stat: "8:0 rbytes=1 wbytes=2 …" per device.
func (m *Meter) ioStat(name string, disks map[string]bool) pair {
	var out pair
	for line := range strings.Lines(m.text(name)) {
		f := strings.Fields(line)
		if len(f) == 0 || !disks[f[0]] {
			continue
		}
		for _, kv := range f[1:] {
			k, v, _ := strings.Cut(kv, "=")
			n, _ := strconv.ParseUint(v, 10, 64)
			switch k {
			case "rbytes":
				out[0] += n
			case "wbytes":
				out[1] += n
			}
		}
	}
	return out
}

// network returns the counters of the interfaces that a default route goes
// through. Others, such as those of containers, carry the same data again, or
// data that stays on the server.
func (m *Meter) network() map[string]pair {
	out := map[string]pair{}
	for line := range strings.Lines(m.text("proc/net/route")) {
		// Iface Destination Gateway Flags …, in hexadecimal.
		if f := strings.Fields(line); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			out[f[0]] = pair{}
		}
	}
	for line := range strings.Lines(m.text("proc/net/ipv6_route")) {
		// Destination and its length first, the interface last. lo has the
		// route that refuses what no other route takes.
		if f := strings.Fields(line); len(f) == 10 && strings.Trim(f[0], "0") == "" && f[1] == "00" && f[9] != "lo" {
			out[f[9]] = pair{}
		}
	}
	for line := range strings.Lines(m.text("proc/net/dev")) {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), ":")
		f := strings.Fields(rest)
		if _, wanted := out[name]; !ok || !wanted || len(f) < 9 {
			continue
		}
		in, _ := strconv.ParseUint(f[0], 10, 64)
		sent, _ := strconv.ParseUint(f[8], 10, 64)
		out[name] = pair{in, sent}
	}
	return out
}

// diskTypes are the file systems of disks. The size of others, such as of
// memory or of another server's, says nothing about this one's disks.
var diskTypes = []string{"ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs", "zfs"}

// maxDisks is how many file systems are measured.
const maxDisks = 16

// space returns how full the server's file systems are, each once, by path.
func (m *Meter) space() []Disk {
	at := map[string]string{} // the shortest path of each device
	for line := range strings.Lines(m.text("proc/self/mountinfo")) {
		// ID parent major:minor root path options [optional…] - type source …
		before, after, ok := strings.Cut(line, " - ")
		f, kind := strings.Fields(before), strings.Fields(after)
		if !ok || len(f) < 6 || len(kind) == 0 {
			continue
		}
		p := unescape(f[4])
		// The root is measured whatever it is on, such as in a container.
		if p != "/" && (!slices.Contains(diskTypes, kind[0]) || p == "/boot" || strings.HasPrefix(p, "/boot/")) {
			continue
		}
		if slices.Contains(strings.Split(f[5], ","), "ro") {
			continue // it cannot fill up
		}
		dev := f[2]
		if kind[0] == "btrfs" || kind[0] == "zfs" {
			dev = kind[1] // each part of it has a number of its own
		}
		if old, ok := at[dev]; !ok || len(p) < len(old) {
			at[dev] = p
		}
	}
	paths := slices.Sorted(maps.Values(at))
	var out []Disk
	for _, p := range paths[:min(len(paths), maxDisks)] {
		if d, err := m.Space(p); err == nil && d.Size > 0 {
			d.Path = p
			out = append(out, d)
		}
	}
	return out
}

// unescape reads a path as mountinfo has it, with \040 for a space.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (m *Meter) text(name string) string {
	b, err := fs.ReadFile(m.Root, path.Clean(name))
	if err != nil {
		return ""
	}
	return string(b)
}

func (m *Meter) number(name string) uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(m.text(name)), 10, 64)
	return n
}

// fields reads a file of lines with a name and a number.
func (m *Meter) fields(name string) map[string]uint64 {
	out := map[string]uint64{}
	sc := bufio.NewScanner(bytes.NewReader([]byte(m.text(name))))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) >= 2 {
			if n, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				out[f[0]] = n
			}
		}
	}
	return out
}

func (m *Meter) field(file, name string) uint64 { return m.fields(file)[name] }
