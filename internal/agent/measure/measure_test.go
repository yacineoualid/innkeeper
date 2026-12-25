// SPDX-License-Identifier: AGPL-3.0-only

package measure

import (
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"
	"testing/fstest"
	"time"
)

// server is a file system as the kernel of a small server shows it.
func server(files map[string]string) fstest.MapFS {
	all := map[string]string{
		"proc/stat":    "cpu  1000 0 500 8000 400 50 50 0 0 0\ncpu0 1 2 3 4 5 6 7 8 9 10\n",
		"proc/loadavg": "1.25 0.80 0.50 2/300 4711\n",
		"proc/meminfo": "MemTotal: 2000 kB\nMemFree: 100 kB\nMemAvailable: 1500 kB\nSwapTotal: 1000 kB\nSwapFree: 750 kB\n",
		"proc/vmstat":  "nr_free_pages 1\noom_kill 3\n",
		"proc/diskstats": " 254 0 vda 10 0 1000 5 20 0 2000 9 0 4 8\n 254 1 vda1 10 0 1000 5 20 0 2000 9 0 4 8\n" +
			" 252 0 dm-0 10 0 1000 5 20 0 2000 9 0 4 8\n",
		"proc/net/route": "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n" +
			"eth0\t00000000\t0100000A\t0003\t0\t0\t0\t00000000\neth1\t0000000A\t00000000\t0001\t0\t0\t0\t00FFFFFF\n",
		"proc/net/ipv6_route": "00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe80 00000400 1 0 00000003     eth2\n" +
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 0 ffffffff 1 0 00200200       lo\n",
		"proc/net/dev": "Inter-|   Receive  |  Transmit\n face |bytes packets\n" +
			"    lo: 900 1 0 0 0 0 0 0 900 1 0 0 0 0 0 0\n  eth0: 100 1 0 0 0 0 0 0 200 1 0 0 0 0 0 0\n" +
			"  eth1: 5000 1 0 0 0 0 0 0 5000 1 0 0 0 0 0 0\n  eth2: 10 1 0 0 0 0 0 0 20 1 0 0 0 0 0 0\n",
		"proc/self/mountinfo": "1 0 254:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw\n" +
			"2 1 254:1 /srv /srv/again rw - ext4 /dev/vda1 rw\n" +
			"3 1 254:16 / /mnt/my\\040backups rw shared:2 shared:3 - xfs /dev/vdb rw\n" +
			"4 1 254:3 / /boot rw - ext4 /dev/vda3 rw\n5 1 0:20 / /run rw - tmpfs tmpfs rw\n" +
			"6 1 7:0 / /opt/image ro,nosuid - ext4 /dev/loop0 ro\n7 1 0:9 / /gone rw - ext4 /dev/vdc rw\n",
		"sys/block/vda/dev":        "254:0\n",
		"sys/block/vda/device/x":   "",
		"sys/block/dm-0/dev":       "252:0\n",
		"sys/block/loop0/dev":      "7:0\n",
		dir + "/cpu.stat":          "usage_usec 5000000\nuser_usec 1\nnr_throttled 5\n",
		dir + "/memory.events":     "low 0\noom 1\noom_kill 1\n",
		dir + "/memory.current":    "1000000\n",
		dir + "/memory.stat":       "anon 1\ninactive_file 400000\n",
		dir + "/pids.current":      "7\n",
		dir + "/io.stat":           "254:0 rbytes=100 wbytes=200 rios=1\n252:0 rbytes=100 wbytes=200\n",
		"sys/fs/cgroup/cpu.stat":   "usage_usec 9\n",
		"proc/sys/kernel/hostname": "x",
	}
	maps.Copy(all, files)
	out := fstest.MapFS{}
	for name, text := range all {
		out[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return out
}

const dir = "sys/fs/cgroup/user.slice/user-100000.slice"

func fakeSpace(path string) (Disk, error) {
	switch path {
	case "/gone":
		return Disk{}, errors.New("no such file or directory")
	case "/":
		return Disk{Size: 100, Used: 60, Files: 10, FilesUsed: 1}, nil
	}
	return Disk{Size: 1000, Used: 1}, nil
}

func TestMeasure(t *testing.T) {
	m := &Meter{Root: server(nil), Space: fakeSpace}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	if s, ok := m.Measure(at, []uint32{100000, 100001}); ok {
		t.Fatalf("the first reading gave %+v", s)
	}
	m.Root = server(map[string]string{
		// 1000 ticks more: 300 at work, 500 idle, 150 waited, 50 stolen.
		"proc/stat":            "cpu  1200 0 600 8500 550 50 50 50 0 0\n",
		"proc/vmstat":          "oom_kill 5\n",
		"proc/diskstats":       " 254 0 vda 10 0 1010 5 20 0 2004 9 0 4 8\n 252 0 dm-0 10 0 9000 5 20 0 9000 9 0 4 8\n",
		"proc/net/dev":         "  eth0: 1100 1 0 0 0 0 0 0 2200 1 0 0 0 0 0 0\n  eth2: 15 1 0 0 0 0 0 0 21 1 0 0 0 0 0 0\n",
		dir + "/cpu.stat":      "usage_usec 35000000\nnr_periods 600\nnr_throttled 45\n",
		dir + "/memory.events": "low 0\noom 3\noom_kill 2\n", dir + "/pids.events": "max 4\n",
		dir + "/io.stat": "254:0 rbytes=1100 wbytes=2200 rios=1\n252:0 rbytes=9999 wbytes=9999\n",
	})
	s, ok := m.Measure(at.Add(time.Minute), []uint32{100000, 100001, 100002})
	if !ok {
		t.Fatal("no sample")
	}
	want := Server{
		CPU: 0.3, Waiting: 0.15, Stolen: 0.05, Load: 1.25,
		MemoryUsed: 500 * 1024, MemoryAll: 2000 * 1024, SwapUsed: 250 * 1024, SwapAll: 1000 * 1024,
		DiskRead: 10 * 512, DiskWritten: 4 * 512, Received: 1005, Sent: 2001, MemoryKills: 2,
		Disks: []Disk{{Path: "/", Size: 100, Used: 60, Files: 10, FilesUsed: 1}, {Path: "/mnt/my backups", Size: 1000, Used: 1}},
	}
	for _, p := range []struct{ got, want *float64 }{{&s.Server.CPU, &want.CPU}, {&s.Server.Waiting, &want.Waiting}, {&s.Server.Stolen, &want.Stolen}} {
		if math.Abs(*p.got-*p.want) < 1e-9 {
			*p.got = *p.want
		}
	}
	if s.Took != time.Minute || !reflect.DeepEqual(s.Server, want) {
		t.Errorf("took %v, server\n%+v, want\n%+v", s.Took, s.Server, want)
	}
	projects := map[uint32]Project{
		100000: {CPU: 30 * time.Second, Memory: 600000, Processes: 7, DiskRead: 1000, DiskWritten: 2000, Slowed: 4 * time.Second, Ended: 1, Refused: 4},
		100001: {}, // it has no slice
		// 100002 is new here, and may have counted for long.
	}
	if !reflect.DeepEqual(s.Projects, projects) {
		t.Errorf("projects %+v, want %+v", s.Projects, projects)
	}

	// All of the project's programs ended, and then one began: its slice
	// counts from 0 again.
	m.Root = server(map[string]string{dir + "/cpu.stat": "usage_usec 2000000\n", dir + "/io.stat": ""})
	if s, _ = m.Measure(at.Add(2*time.Minute), []uint32{100000}); s.Projects[100000].CPU != 2*time.Second || s.Projects[100000].DiskRead != 0 {
		t.Errorf("after a new start: %+v", s.Projects)
	}
	// The clock was set back: no sample, and the next one is right again.
	if _, ok := m.Measure(at, nil); ok {
		t.Error("a sample of negative length")
	}
	if s, ok := m.Measure(at.Add(time.Minute), nil); !ok || s.Took != time.Minute || s.Server.CPU != 0 {
		t.Errorf("after the clock went back: %+v, %v", s, ok)
	}
}

// TestNothingThere shows that a server without these files does not stop the
// agent.
func TestNothingThere(t *testing.T) {
	m := &Meter{Root: fstest.MapFS{}, Space: fakeSpace}
	at := time.Now()
	m.Measure(at, []uint32{100000})
	s, ok := m.Measure(at.Add(time.Minute), []uint32{100000})
	if !ok || !reflect.DeepEqual(s.Server, Server{}) || s.Projects[100000] != (Project{}) {
		t.Errorf("%+v, %v", s, ok)
	}
}

func TestThisServer(t *testing.T) {
	m := New()
	at := time.Now()
	m.Measure(at, nil)
	s, ok := m.Measure(at.Add(time.Second), nil)
	if !ok || s.Server.MemoryAll == 0 || !slices.ContainsFunc(s.Server.Disks, func(d Disk) bool { return d.Path == "/" && d.Used <= d.Size }) {
		t.Errorf("%+v, %v", s, ok)
	}
}
