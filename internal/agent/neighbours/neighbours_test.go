// SPDX-License-Identifier: AGPL-3.0-only

package neighbours

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	first = 100000 // the first project's user ID, as in account.MinUID
	anna  = first
	bert  = first + 1
	hello = "hello"
)

func TestAssemble(t *testing.T) {
	code, err := assemble([]ins{goTo("end"), movWide(8, 0x1122334455667788), mov(0, -1).as("end"), exit()})
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 5*insSize {
		t.Fatalf("%d bytes", len(code))
	}
	// The jump goes over the one that is as long as two.
	if off := binary.NativeEndian.Uint16(code[2:]); off != 2 {
		t.Errorf("it jumps over %d", off)
	}
	if lo, hi := binary.NativeEndian.Uint32(code[insSize+4:]), binary.NativeEndian.Uint32(code[2*insSize+4:]); lo != 0x55667788 || hi != 0x11223344 {
		t.Errorf("the wide number is %x %x", hi, lo)
	}
	if _, err := assemble([]ins{goTo("nowhere")}); err == nil {
		t.Error("a jump to nowhere is taken")
	}
	if _, err := assemble(program(first, 1<<40|7)); err != nil {
		t.Error(err)
	}
}

// slices are control groups of a test, as a server has them: root/user.slice/user-UID.slice, and
// system.slice beside it. It is a level deeper than on a server, as in a container.
type slices struct {
	t    *testing.T
	root string
}

func newSlices(t *testing.T) *slices {
	t.Helper()
	skip := t.Skipf
	if os.Getenv("INNKEEPER_TEST_SYSTEM") != "" {
		skip = t.Fatalf // this is a server on which it has to work
	}
	if os.Geteuid() != 0 {
		skip("only root can try the program in the kernel")
	}
	at := Root
	if _, err := os.Stat(filepath.Join(at, "unified", "cgroup.procs")); err == nil {
		at = filepath.Join(at, "unified")
	}
	if dir, err := os.Open(at); err == nil {
		have, _ := attached(dir)
		_ = dir.Close()
		for name := range have {
			if ours(name) {
				skip("this server keeps its projects apart already, and what is tried here with them")
			}
		}
	}
	s := &slices{t: t, root: filepath.Join(at, "iktest-neighbours-"+strconv.Itoa(os.Getpid()))}
	if err := os.Mkdir(s.root, 0o755); err != nil { //nolint:gosec // as others are
		skip("there can be no control groups here: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(s.root) })
	for _, d := range []string{"system.slice", "system.slice/mariadb.service", userSlice, s.of(0), s.of(anna), s.of(anna) + "/app.service", s.of(bert)} {
		if err := os.Mkdir(filepath.Join(s.root, d), 0o755); err != nil { //nolint:gosec // as above
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for range 50 {
				if err := os.Remove(filepath.Join(s.root, d)); err == nil || errors.Is(err, os.ErrNotExist) {
					return
				}
				time.Sleep(10 * time.Millisecond) // somebody in it still ends
			}
		})
	}
	return s
}

func (s *slices) of(uid int) string { return fmt.Sprintf("%s/user-%d.slice", userSlice, uid) }

// start runs this test's binary as a user in a control group, to do what TestChild has.
func (s *slices) start(uid int, group string, args ...string) (*exec.Cmd, io.Reader) {
	s.t.Helper()
	dir, err := os.Open(filepath.Join(s.root, group))
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	cmd := exec.Command("/proc/self/exe", "-test.run=^TestChild$") //nolint:gosec // itself
	cmd.Env = append(os.Environ(), "IK_CHILD="+strings.Join(args, " "))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}, UseCgroupFD: true, CgroupFD: int(dir.Fd()), //nolint:gosec // small
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	return cmd, out
}

// listens has a user answer at an address until the test ends.
func (s *slices) listens(uid int, group, kind, addr string) {
	s.t.Helper()
	cmd, out := s.start(uid, group, "listen", kind, addr)
	s.t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	b := make([]byte, 2)
	if _, err := io.ReadFull(out, b); err != nil || string(b) != "up" {
		s.t.Fatalf("%s %s: %q, %v", kind, addr, b, err)
	}
}

// asks says what a user hears from an address: "hello", or what went wrong.
func (s *slices) asks(uid int, group, kind, addr string) string {
	s.t.Helper()
	cmd, out := s.start(uid, group, "ask", kind, addr)
	b, _ := io.ReadAll(out)
	_ = cmd.Wait()
	said, _, _ := strings.Cut(string(b), "\n")
	return said
}

const protoUDPLite = 136

// socket opens one for a kind of question: tcp, udp, udplite, or udp with options in its header. With a
// port behind it, such as tcp:26390, it is from there.
func socket(kind, addr string) (int, unix.Sockaddr, error) {
	kind, port, _ := strings.Cut(kind, ":")
	a, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil {
		return 0, nil, err
	}
	family, typ, proto := unix.AF_INET6, unix.SOCK_DGRAM, 0
	var to unix.Sockaddr
	if ip := a.IP.To4(); ip != nil {
		family = unix.AF_INET
		to = &unix.SockaddrInet4{Port: a.Port, Addr: [4]byte(ip)}
	} else {
		to = &unix.SockaddrInet6{Port: a.Port, Addr: [16]byte(a.IP.To16())}
	}
	switch kind {
	case "tcp":
		typ = unix.SOCK_STREAM
	case "udplite":
		proto = protoUDPLite
	}
	fd, err := unix.Socket(family, typ, proto)
	if err != nil {
		return 0, nil, err
	}
	if port != "" {
		n, _ := strconv.Atoi(port)
		from := unix.Sockaddr(&unix.SockaddrInet4{Port: n, Addr: [4]byte{127, 0, 0, 1}})
		if family == unix.AF_INET6 {
			from = &unix.SockaddrInet6{Port: n, Addr: [16]byte{15: 1}}
		}
		err = errors.Join(unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1), unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1), unix.Bind(fd, from))
	}
	switch kind {
	case "udp-options":
		err = unix.SetsockoptString(fd, unix.IPPROTO_IP, unix.IP_OPTIONS, "\x01\x01\x01\x00")
	case "udp-routed":
		// The last stop of a route, which is the one where it goes.
		route := append([]byte{0, 2, 4, 0, 0, 0, 0, 0}, a.IP.To16()...)
		err = unix.SetsockoptString(fd, unix.IPPROTO_IPV6, unix.IPV6_RTHDR, string(route))
	}
	return fd, to, err
}

// TestChild is what the other programs of these tests do.
func TestChild(t *testing.T) {
	args := strings.Fields(os.Getenv("IK_CHILD"))
	if len(args) != 3 {
		t.Skip("this is for the other tests")
	}
	defer os.Exit(0)
	fd, addr, err := socket(args[1], args[2])
	if err != nil {
		fmt.Println(err)
		return
	}
	wait := unix.Timeval{Sec: 0, Usec: 400_000}
	b := make([]byte, 10)
	if args[0] == "ask" {
		_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &wait)
		_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &wait)
		if err := unix.Connect(fd, addr); err != nil {
			fmt.Println("connect:", err)
			return
		}
		if !strings.HasPrefix(args[1], "tcp") {
			if _, err := unix.Write(fd, []byte("x")); err != nil {
				fmt.Println("send:", err)
				return
			}
		}
		n, err := unix.Read(fd, b)
		if err != nil {
			fmt.Println("read:", err)
			return
		}
		fmt.Println(string(b[:n]))
		return
	}
	if err := errors.Join(unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1), unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1), unix.Bind(fd, addr)); err != nil {
		fmt.Println(err)
		return
	}
	if args[1] == "tcp" {
		_ = unix.Listen(fd, 10)
	}
	fmt.Print("up")
	for {
		if args[1] == "tcp" {
			c, _, err := unix.Accept(fd)
			if err != nil {
				return
			}
			_, _ = unix.Write(c, []byte(hello))
			_ = unix.Close(c)
			continue
		}
		_, from, err := unix.Recvfrom(fd, b, 0)
		if err != nil {
			return
		}
		_ = unix.Sendto(fd, []byte(hello), 0, from)
	}
}

func hasIPv6() bool {
	l, err := net.Listen("tcp", "[::1]:0") //nolint:noctx // at once
	if err != nil {
		return false
	}
	return l.Close() == nil
}

// TestNeighbours has two projects and the server's own programs ask each other, in the kernel that
// runs here.
func TestNeighbours(t *testing.T) {
	s := newSlices(t)
	// Below what the system hands out to any program (32768 and more), so that they are free.
	const (
		redis, dns, maria, lite, all = "127.0.0.1:26379", "127.0.0.1:26381", "127.0.0.1:26306", "127.0.0.1:26382", "0.0.0.0:26383"
		redis6, dns6, maria6         = "[::1]:26379", "[::1]:26381", "[::1]:26306"
	)
	app, system := s.of(anna)+"/app.service", "system.slice/mariadb.service"
	s.listens(anna, app, "tcp", redis)
	s.listens(anna, app, "udp", dns)
	s.listens(anna, app, "tcp", all)
	s.listens(27, system, "tcp", maria)
	six := hasIPv6()
	if six {
		s.listens(anna, app, "tcp", redis6)
		s.listens(anna, app, "udp", dns6)
		s.listens(27, system, "tcp", maria6)
	} else if t.Log("there is no IPv6 here"); os.Getenv("INNKEEPER_TEST_SYSTEM") != "" {
		t.Error("a server has it")
	}
	hasLite := false
	if fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, protoUDPLite); err == nil {
		_ = unix.Close(fd)
		s.listens(anna, app, "udplite", lite)
		hasLite = true
	}

	type question struct {
		who, kind, addr string
		uid             int
		group           string
		closed          bool
	}
	questions := []question{
		{"the project itself", "tcp", redis, anna, s.of(anna), false},
		{"the project itself", "udp", dns, anna, s.of(anna), false},
		{"another project", "tcp", redis, bert, s.of(bert), true},
		{"another project", "udp", dns, bert, s.of(bert), true},
		{"another project, at another address", "tcp", "127.8.8.8:26383", bert, s.of(bert), true},
		{"another project, with options", "udp-options", dns, bert, s.of(bert), true},
		// What runs as another project's user outside of its slice, and what has one of the IDs
		// that a project gives out, as in its containers.
		{"another project, outside of its slice", "tcp", redis, bert, "system.slice", true},
		{"a container of another project", "tcp", redis, 1_000_000_000, s.of(bert), true},
		// Who listens has just closed a connection from this port, and remembers that for a minute.
		{"the project itself, from a port", "tcp:26390", redis, anna, s.of(anna), false},
		{"another project, from the same port", "tcp:26390", redis, bert, s.of(bert), true},
		{"another project, to MariaDB", "tcp", maria, bert, s.of(bert), false},
		{"the project, to MariaDB", "tcp", maria, anna, app, false},
		{"the server itself", "tcp", redis, 0, "system.slice", false},
		{"a program of the server's, such as the edge", "udp", dns, 33, system, false},
		{"somebody who looks after the server", "tcp", redis, 0, s.of(0), false},
	}
	if hasLite {
		questions = append(questions, question{"another project, with UDP-Lite", "udplite", lite, bert, s.of(bert), true})
	}
	if six {
		questions = append(questions,
			question{"the project itself", "tcp", redis6, anna, s.of(anna), false},
			question{"the project itself", "udp", dns6, anna, s.of(anna), false},
			question{"another project", "tcp", redis6, bert, s.of(bert), true},
			question{"another project", "udp", dns6, bert, s.of(bert), true},
			question{"the project itself, from a port", "tcp:26390", redis6, anna, s.of(anna), false},
			question{"another project, from the same port", "tcp:26390", redis6, bert, s.of(bert), true},
			question{"another project, to MariaDB", "tcp", maria6, bert, s.of(bert), false},
			question{"the server itself", "tcp", redis6, 0, "system.slice", false},
		)
	}
	others := 0
	ask := func(on bool) {
		t.Helper()
		for _, q := range questions {
			got, want := s.asks(q.uid, q.group, q.kind, q.addr), hello
			if on && q.closed {
				// That no answer comes is not enough: somebody may only want to tell something.
				if want = "send: operation not permitted"; strings.HasPrefix(q.kind, "tcp") {
					want = "connect: operation now in progress"
				}
			}
			if got != want {
				t.Errorf("with the program: %v. %s asks %s %s: %q", on, q.who, q.kind, q.addr, got)
			}
		}
		// A header that only says where a packet has been: here it is dropped for that alone.
		if six {
			got := s.asks(bert, s.of(bert), "udp-routed", dns6)
			if refused := strings.HasPrefix(got, "send:"); refused != on {
				t.Errorf("with the program: %v. A routed packet: %q", on, got)
			}
		}
	}
	// count says what our program is called, and checks how many there are.
	count := func(want int) string {
		t.Helper()
		dir, err := os.Open(s.root)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = dir.Close() }()
		have, err := attached(dir)
		if err != nil {
			t.Fatal(err)
		}
		n, name := 0, ""
		for k, ids := range have {
			if ours(k) {
				n, name = n+len(ids), k
			}
		}
		if n := len(have["others"]); n != others {
			t.Errorf("of somebody else's programs %d are there, want %d", n, others)
		}
		if n != want {
			t.Errorf("%d programs are there, want %d: %v", n, want, have)
		}
		return name
	}
	keep := func(on bool) {
		t.Helper()
		if err := Keep(s.root, first, on); err != nil {
			t.Fatal(err)
		}
	}
	ask(false)
	keep(false)
	count(0)
	keep(true)
	name := count(1)
	ask(true)

	// Bert listens where Anna's program expects a service of its own. It gets no answer, and waits. He
	// does not get to be that service by coming to meet it, either.
	const his, hers = "127.0.0.1:26392", "127.0.0.1:26391"
	s.listens(bert, s.of(bert), "tcp", his)
	waits, out := s.start(anna, app, "ask", "tcp:26391", his)
	time.Sleep(100 * time.Millisecond)
	met := s.asks(bert, s.of(bert), "tcp:26392", hers)
	b, _ := io.ReadAll(out)
	_ = waits.Wait()
	if heard, _, _ := strings.Cut(string(b), "\n"); met != "connect: operation now in progress" || heard != met {
		t.Errorf("they meet: he hears %q, and she %q", met, heard)
	}
	keep(true)
	if again := count(1); again != name {
		t.Errorf("it was %s, and is %s", name, again)
	}

	// An older one goes once the newer one is there.
	dir, err := os.Open(s.root)
	if err != nil {
		t.Fatal(err)
	}
	code, err := assemble([]ins{mov(0, pass), exit()})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := attach(dir, prefix+"old", code); err != nil {
			t.Fatal(err)
		}
	}
	// One that is somebody else's stays.
	if err := attach(dir, "others", code); err != nil {
		t.Fatal(err)
	}
	others = 1
	_ = dir.Close()
	keep(true)
	if again := count(1); again != name {
		t.Errorf("after an older one, it is %s", again)
	}
	keep(false)
	count(0)
	ask(false)
}

// The kernel stops looking through a program when a signal comes, and Go sends many to itself.
func TestLoadUnderSignals(t *testing.T) {
	s := newSlices(t)
	dir, err := os.Open(filepath.Join(s.root, "system.slice"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	code, err := assemble(program(first, 7))
	if err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	process, thread := unix.Getpid(), unix.Gettid()
	var over atomic.Bool
	defer over.Store(true)
	for range 2 {
		go func() {
			for !over.Load() {
				_ = unix.Tgkill(process, thread, unix.SIGURG)
			}
		}()
	}
	for range 20 {
		if err := attach(dir, "iktest_signals", code); err != nil {
			t.Fatal(err)
		}
	}
	over.Store(true)
	have, err := attached(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(have["iktest_signals"]); n != 20 {
		t.Errorf("%d of 20 are there: %v", n, have)
	}
	for _, ids := range have {
		for _, id := range ids {
			if err := detach(dir, id); err != nil {
				t.Error(err)
			}
		}
	}
	// Signals reach the thread again.
	var now unix.Sigset_t
	if err := unix.PthreadSigmask(unix.SIG_BLOCK, nil, &now); err != nil || now.Val[0]&(1<<(unix.SIGURG-1)) != 0 {
		t.Errorf("signals are still held back: %x, %v", now.Val[0], err)
	}
}

func TestKeepWhereItCannotBe(t *testing.T) {
	if err := Keep(t.TempDir(), first, true); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Errorf("in a folder: %v", err)
	}
}
