// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

var alice = Account{Name: "alice", UID: 100000, IDBase: 1_000_000_000, IDCount: 65536}

// web is a service with about everything.
func web() *agentv1.ContainerServiceSpec {
	return &agentv1.ContainerServiceSpec{
		Name: "web", Image: "ghcr.io/me/app:2", Restart: "always", Hostname: "www", User: "70:70", WorkingDir: "/srv",
		Command: &agentv1.StringList{Values: []string{"sh", "-c", "echo \"$HOME\" 100%\nexit"}},
		Environment: []*agentv1.ContainerVariable{
			{Name: "URL", Parts: []*agentv1.SealedValue{{Value: "db://u:"}, {Value: "s3cret"}, {Value: "@db"}}},
			{Name: "CONTAINERS_CONF", Parts: []*agentv1.SealedValue{{Value: "/x\n/y"}}},
			{Name: "EMPTY"},
		},
		Ports: []*agentv1.ContainerPort{{ContainerPort: 80, Port: 20001}},
		Mounts: []*agentv1.ContainerMount{
			{Kind: "folder", Source: "config", Target: "/etc/app", ReadOnly: true},
			{Kind: "volume", Source: "data", Target: "/data"},
			{Kind: "tmpfs", Target: "/cache", SizeBytes: 1 << 20},
			{Kind: "folder", Source: "", Target: "/app"},
		},
		Files:     []*agentv1.ContainerFile{{Target: "/etc/one.conf", Content: "x", Mode: 0o440}},
		DependsOn: []*agentv1.ContainerDependency{{Service: "db", Condition: "healthy"}},
		Init:      true, ReadOnly: true, ShmSizeBytes: 64 << 20, StopSignal: "SIGINT", StopGraceSeconds: 60,
		CapDrop: []string{"ALL"}, MemoryMaxBytes: 256 << 20, TasksMax: 100,
	}
}

// webImage is the ID of the image that service has.
const webImage = "5d41402abc4b2a76b9719d911017c5925d41402abc4b2a76b9719d911017c592"

func service(spec *agentv1.ContainerServiceSpec) Service {
	return Service{
		Account: alice, App: "shop", Network: 7, Spec: spec, Host: 12, Limits: true, PortsUnit: "ports.service",
		Image: ImageConfig{ID: webImage},
	}
}

func TestUnitFile(t *testing.T) {
	s := service(web())
	s.Secrets = []string{"CONTAINERS_CONF"}
	s.DNS = "10.0.2.3"
	got := s.UnitFile()
	line := func(prefix string) string {
		for l := range strings.Lines(got) {
			if strings.HasPrefix(l, prefix) {
				return strings.TrimSpace(l)
			}
		}
		return ""
	}
	mounts := "/run/innkeeper/mounts/alice/shop/web"
	want := "ExecStart=/usr/bin/innkeeperd container run shop.web run --detach --rm --replace --pull=never --name shop.web --cgroups=split --sdnotify=ignore --log-driver=journald" +
		" --security-opt no-new-privileges --http-proxy=false --no-healthcheck --network shop.net --ip 10.223.7.12 --hostname www --dns 10.0.2.3" +
		" --no-hosts --volume " + mounts + "/hosts:/etc/hosts:ro --env-file " + mounts + `/env --secret shop.web.env0,type=env,target=CONTAINERS_CONF` +
		" --publish 127.0.0.1:20001:80 --volume " + mounts + "/folder0:/etc/app:ro --volume shop_data:/data --tmpfs /cache:mode=1777,size=1048576" +
		" --volume " + mounts + "/folder1:/app --volume " + mounts + "/file0:/etc/one.conf:ro --user 70:70 --workdir /srv --init --read-only --read-only-tmpfs=false" +
		" --shm-size 67108864b --stop-signal SIGINT --cap-drop ALL --memory 268435456b --pids-limit 100" +
		" " + webImage + " ${INNKEEPER_WORD_0} ${INNKEEPER_WORD_1} ${INNKEEPER_WORD_2}"
	if l := line("ExecStart="); l != want {
		t.Errorf("command:\n got %s\nwant %s", l, want)
	}
	for _, l := range []string{
		"Requires=innkeeper-ctr-alice.service ports.service",
		"After=network.target innkeeper-ctr-alice.service ports.service innkeeper-ctr-alice-shop.db.service",
		"ExecStartPre=+/usr/bin/nsenter --mount=/proc/1/ns/mnt -- /usr/bin/innkeeperd container prepare alice shop web",
		"ExecStartPre=-/usr/bin/podman unshare /usr/bin/innkeeperd container free shop.web shop.net 10.223.7.0/24 10.223.7.12",
		"ExecStartPre=-/usr/bin/podman secret rm --ignore shop.web.env0",
		"ExecStartPre=/usr/bin/podman secret create shop.web.env0 " + mounts + "/env0",
		"ExecStartPost=+/usr/bin/nsenter --mount=/proc/1/ns/mnt -- /usr/bin/innkeeperd container started alice shop web",
		"ExecStop=/usr/bin/podman stop --ignore --time 60 shop.web",
		"ExecStopPost=+/usr/bin/nsenter --mount=/proc/1/ns/mnt -- /usr/bin/innkeeperd container clean alice shop web",
		"EnvironmentFile=/etc/innkeeper/container-apps/alice/shop/web.words", "StandardOutput=null", "StandardError=journal",
		"Restart=always", "TimeoutStopSec=80", "User=alice", "Slice=user-100000.slice", "ProtectHome=tmpfs", "BindPaths=/home/.innkeeper/containers/alice",
	} {
		if !strings.Contains(got, "\n"+l+"\n") {
			t.Errorf("no line %q in\n%s", l, got)
		}
	}
	// Podman needs its setuid helpers; its containers get no new privileges.
	if strings.Contains(got, "NoNewPrivileges") {
		t.Error("the unit sets NoNewPrivileges")
	}
	// Every account can read a unit: not what the container runs, either.
	if strings.Contains(got, "s3cret") || strings.Contains(got, "$HOME") || strings.Contains(got, "echo") {
		t.Errorf("a secret or the command in the unit:\n%s", got)
	}
	if w := string(s.wordsFile()); w != "INNKEEPER_WORD_0=\"sh\"\nINNKEEPER_WORD_1=\"-c\"\nINNKEEPER_WORD_2=\"echo \\\"\\$HOME\\\" 100%\nexit\"\n" {
		t.Errorf("the words:\n%s", w)
	}

	if h := holderUnit(alice); !strings.Contains(h, "\nExecStartPre=+/usr/bin/nsenter --mount=/proc/1/ns/mnt -- /usr/bin/innkeeperd container hold alice 100000\nExecStart=/usr/bin/innkeeperd container run 0.holder run ") ||
		!strings.Contains(h, " --rootfs /opt/innkeeper/pause:O /pause -P\nExecStop=/usr/bin/podman stop --ignore --time 2 0.holder\nExecStopPost=-/usr/bin/podman rm --force --ignore 0.holder\nRestart=always\n") ||
		!strings.Contains(h, "\nUser=alice\n") || strings.Contains(h, "%!") {
		t.Errorf("the holder's unit:\n%s", h)
	}

	// SELinux, and a server whose control groups cannot limit a container.
	s.SELinux, s.Limits = true, false
	if l := s.UnitFile(); !strings.Contains(l, "/folder0:/etc/app:ro,z ") || !strings.Contains(l, "/folder1:/app:z ") || strings.Contains(l, "--memory") {
		t.Errorf("with SELinux and without limits:\n%s", l)
	}
	// Without ports, the unit does without the rule on them.
	bare := service(&agentv1.ContainerServiceSpec{Name: "db", Image: "postgres", Restart: "no"}).UnitFile()
	if strings.Contains(bare, "ports.service") || !strings.Contains(bare, "--hostname db ") || !strings.Contains(bare, "--time 10 ") {
		t.Errorf("a bare service:\n%s", bare)
	}
}

func TestProgram(t *testing.T) {
	list := func(w ...string) *agentv1.StringList { return &agentv1.StringList{Values: w} }
	str := func(s string) *string { return &s }
	for name, tc := range map[string]struct {
		entrypoint, command *agentv1.StringList
		image               []string
		ep                  *string
		words               []string
	}{
		"the image's own":    {image: []string{"/init"}},
		"a command":          {command: list("a", "b"), image: []string{"/init"}, words: []string{"a", "b"}},
		"an entry point":     {entrypoint: list("/x", "y z"), command: list("w"), ep: str(`["/x","y z"]`), words: []string{"w"}},
		"no entry point":     {entrypoint: list(), command: list("w"), ep: str(""), words: []string{"w"}},
		"no command":         {command: list(), image: []string{"/init"}, ep: str(`["/init"]`)},
		"no command, no own": {command: list()},
	} {
		s := service(&agentv1.ContainerServiceSpec{Entrypoint: tc.entrypoint, Command: tc.command})
		s.Image.Entrypoint = tc.image
		ep, words := s.program()
		if (ep == nil) != (tc.ep == nil) || (ep != nil && *ep != *tc.ep) || !slices.Equal(words, tc.words) {
			t.Errorf("%s: %v %q", name, ep, words)
		}
	}
}

// TestWords has a unit with an entry point, and words that would mean
// something to systemd in it.
func TestWords(t *testing.T) {
	s := service(&agentv1.ContainerServiceSpec{
		Name: "x", Entrypoint: &agentv1.StringList{Values: []string{"/a b", `"`}}, Command: &agentv1.StringList{Values: []string{"`x` \\", ""}},
	})
	if c := s.command(); !strings.HasSuffix(c, " --entrypoint ${INNKEEPER_ENTRYPOINT} "+webImage+" ${INNKEEPER_WORD_0} ${INNKEEPER_WORD_1}") {
		t.Errorf("command %s", c)
	}
	if got, want := string(s.wordsFile()), "INNKEEPER_ENTRYPOINT=\"[\\\"/a b\\\",\\\"\\\\\\\"\\\"]\"\nINNKEEPER_WORD_0=\"\\`x\\` \\\\\"\nINNKEEPER_WORD_1=\"\"\n"; got != want {
		t.Errorf("words:\n got %s\nwant %s", got, want)
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"":                 `""`,
		"--name=a.b/c:d@e": "--name=a.b/c:d@e",
		"a b":              `"a b"`,
		`"\`:               `"\"\\"`,
		"$HOME ${X} 100%n": `"$$HOME $${X} 100%%n"`,
		"a\n\tb\x7f":       `"a\x0a\x09b\x7f"`,
		"é;'|&":            `"é;'|&"`,
	} {
		if got := quote(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

// TestQuoteSystemd has systemd itself read quoted arguments.
func TestQuoteSystemd(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("no systemd-analyze")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "x.service")
	args := []string{"a b", `"\`, "$HOME ${X} 100%n %d", "a\n\tb", "é;'|&", ";", "-", ""}
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = quote(a)
	}
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=/bin/true "+strings.Join(words, " ")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("systemd-analyze", "verify", "--man=no", unit).CombinedOutput(); err != nil && bytes.Contains(out, []byte("x.service:")) { //nolint:gosec // a test's file
		t.Errorf("systemd refuses it: %s", out)
	}
}

func TestSplitEnvironment(t *testing.T) {
	long := strings.Repeat("x", maxLine+1)
	spec := &agentv1.ContainerServiceSpec{Environment: []*agentv1.ContainerVariable{
		{Name: "B", Parts: []*agentv1.SealedValue{{Value: `"quoted" $x # `}}},
		{Name: "PEM", Parts: []*agentv1.SealedValue{{Value: "a\nb\n"}}},
		{Name: "CR", Parts: []*agentv1.SealedValue{{Value: "a\r"}}},
		{Name: "LONG", Parts: []*agentv1.SealedValue{{Value: long}}},
		{Name: "discovery.type"},
	}}
	file, secrets := splitEnvironment(spec)
	if string(file) != "B=\"quoted\" $x # \ndiscovery.type=\n" {
		t.Errorf("file %q", file)
	}
	if len(secrets) != 3 || secrets[0] != [2]string{"CR", "a\r"} || secrets[1] != [2]string{"LONG", long} || secrets[2] != [2]string{"PEM", "a\nb\n"} {
		t.Errorf("secrets %.60q", secrets)
	}
}

func TestNames(t *testing.T) {
	// Two services never share a unit, and none has the holder's.
	seen := map[string]string{alice.HolderUnit(): "the holder"}
	for _, n := range [][2]string{{"a-b", "c"}, {"a", "b-c"}, {"a", "b.c"}, {"a-b", "c.d"}, {"a", "service"}} {
		u := ServiceUnit("alice", n[0], n[1])
		if other, ok := seen[u]; ok {
			t.Errorf("%v and %s share %s", n, other, u)
		}
		seen[u] = fmt.Sprint(n)
	}
	// Podman takes the start of an ID for a name: none of ours is hex.
	for _, n := range []string{ContainerName("db", "cafe"), NetworkName("cafe"), VolumeName("cafe", "db"), holderName, holderNetwork} {
		if !strings.ContainsAny(n, "._") {
			t.Errorf("the name %s could be an ID", n)
		}
	}
	for in, want := range map[string]string{
		"docker.io/library/x:1": "docker.io/library/x:1", "r.example:5000/x@sha256:ab": "r.example:5000/x@sha256:ab",
		"r.example:5000/x:1@sha256:ab": "r.example:5000/x@sha256:ab",
	} {
		if got := imageRef(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestAppUpdate(t *testing.T) {
	services := func(names ...string) []*agentv1.ContainerServiceSpec {
		var out []*agentv1.ContainerServiceSpec
		for _, n := range names {
			out = append(out, &agentv1.ContainerServiceSpec{Name: n, Image: "x"})
		}
		return out
	}
	var a App
	if gone, err := a.Update(3, services("db", "web")); err != nil || gone != nil || a.Hosts["db"] != 10 || a.Hosts["web"] != 11 {
		t.Fatalf("%v, %v, %v", a, gone, err)
	}
	// A new service takes a free address; the others keep theirs.
	list := services("cache", "db", "web")
	list[1].Aliases, list[1].Hostname = []string{"database", "db"}, "pg"
	if gone, err := a.Update(3, list); err != nil || gone != nil || a.Hosts["cache"] != 12 || a.Hosts["web"] != 11 {
		t.Fatalf("%v, %v, %v", a, gone, err)
	}
	if got := a.HostsFile(list, "192.0.2.10"); got != "127.0.0.1\tlocalhost\n::1\tlocalhost ip6-localhost ip6-loopback\n192.0.2.10\thost.containers.internal host.docker.internal\n10.223.3.12\tcache\n10.223.3.10\tdb database pg\n10.223.3.11\tweb\n" {
		t.Errorf("hosts:\n%s", got)
	}
	if gone, err := a.Update(3, services("web", "zoo")); err != nil || !slices.Equal(gone, []string{"cache", "db"}) || a.Hosts["zoo"] != 10 || len(a.Hosts) != 2 {
		t.Errorf("%v, %v, %v", a, gone, err)
	}
}

func TestAppImages(t *testing.T) {
	var a App
	use := func(ids map[string]string) string {
		a.UseImages(ids)
		return strings.Join(a.Unused, " ")
	}
	if got := use(map[string]string{"pg:16": "p1", "web:1": "w1"}); got != "" {
		t.Errorf("at first: %q", got)
	}
	if got := use(map[string]string{"pg:16": "p1", "web:1": "w2"}); got != "w1" {
		t.Errorf("a newer image: %q", got)
	}
	// Another name for it: the name goes before the ID.
	if got := use(map[string]string{"pg:16": "p1", "web:2": "w3"}); got != "web:1 w1 w2" {
		t.Errorf("another name: %q", got)
	}
	// Back to an earlier one, which is used again.
	if got := use(map[string]string{"pg:16": "p1", "web:1": "w2"}); got != "web:2 w1 w3" {
		t.Errorf("back: %q", got)
	}
	if got := use(nil); got != "pg:16 web:1 web:2 w1 w3 p1 w2" || len(a.Images) != 0 {
		t.Errorf("removed: %q", got)
	}
}

func TestWriteService(t *testing.T) {
	h := &Host{Root: t.TempDir()}
	spec := web()
	s := service(spec)
	health := &Health{Test: []string{"true"}}
	write := func() bool {
		t.Helper()
		changed, err := h.WriteService(&s, "hosts 1", health)
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if !write() || write() {
		t.Error("the first time changes it, the second does not")
	}
	read := func(name string) string {
		b, err := os.ReadFile(h.path(name))
		if err != nil {
			t.Error(err)
		}
		return string(b)
	}
	if e := read(AppsDir + "/alice/shop/web.env"); e != "URL=db://u:s3cret@db\nEMPTY=\n" {
		t.Errorf("environment %q", e)
	}
	if e := read(AppsDir + "/alice/shop/web.env0"); e != "/x\n/y" {
		t.Errorf("a variable of two lines %q", e)
	}
	// Only root reads what may be secret; the unit is world-readable.
	for name, mode := range map[string]fs.FileMode{
		AppsDir: 0o700, AppsDir + "/alice/shop": 0o700, AppsDir + "/alice/shop/web.env": 0o600, AppsDir + "/alice/shop/web.start.json": 0o600, AppsDir + "/alice/shop/web.words": 0o600,
		unitDir + "/" + s.Unit(): 0o644,
	} {
		if fi, err := os.Stat(h.path(name)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	if l, err := os.Readlink(h.path(wantsDir + "/" + s.Unit())); err != nil || l != unitDir+"/"+s.Unit() {
		t.Errorf("the service does not start with the server: %s, %v", l, err)
	}

	// Neither other names nor another check needs a new start.
	if changed, err := h.WriteService(&s, "hosts 2", &Health{Test: []string{"false"}}); err != nil || changed {
		t.Errorf("new names and check: %v, %v", changed, err)
	}
	if st, err := load(h.Root, "alice", "shop", "web"); err != nil || st.Hosts != "hosts 2" || st.Health.Test[0] != "false" || st.Secrets != 1 ||
		!slices.Equal(st.Folders, []string{"config", ""}) || st.WaitFor[0] != (Wait{"db", "healthy"}) {
		t.Errorf("start %+v, %v", st, err)
	}
	// A new value does, and one that is gone leaves nothing.
	spec.Environment[1].Parts = []*agentv1.SealedValue{{Value: "one line"}}
	if !write() {
		t.Error("a new value changed nothing")
	}
	if _, err := os.Stat(h.path(AppsDir + "/alice/shop/web.env0")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an old secret stays: %v", err)
	}
	spec.Files[0].Content = "y"
	if !write() {
		t.Error("a new file's content changed nothing")
	}

	if err := h.RemoveService("alice", "shop", "web"); err != nil {
		t.Fatal(err)
	}
	if err := h.RemoveApp("alice", "shop"); err != nil {
		t.Fatal(err)
	}
	var left []string
	_ = filepath.WalkDir(h.Root, func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			left = append(left, p)
		}
		return nil
	})
	if len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

func TestLoadRefusesNames(t *testing.T) {
	for _, n := range [][3]string{{"../x", "shop", "web"}, {"alice", "../x", "web"}, {"alice", "shop", "../web"}, {"alice", "shop", ".x"}, {"alice", "shop", ""}} {
		if _, err := load("/", n[0], n[1], n[2]); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%v: %v", n, err)
		}
	}
	for _, args := range [][]string{nil, {"prepare"}, {"prepare", "alice", "shop"}, {"other", "alice", "shop", "web"}, {"hold", "alice", "x"}, {"hold", "../x", "100000"}} {
		if err := Main(context.Background(), args, os.Stdout); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
}

func TestHealthOf(t *testing.T) {
	own := &Health{Test: []string{"CMD-SHELL", "own"}, Interval: 5}
	for name, tc := range map[string]struct {
		in    *agentv1.ContainerHealthCheck
		image *Health
		want  *Health
	}{
		"none":              {},
		"the image's":       {image: own, want: &Health{Test: []string{"/bin/sh", "-c", "own"}, Interval: 5, Timeout: 30, Retries: 3}},
		"off":               {in: &agentv1.ContainerHealthCheck{Disabled: true}, image: own},
		"none in the image": {image: &Health{Test: []string{"NONE"}}},
		"a command": {
			in: &agentv1.ContainerHealthCheck{Test: []string{"pg_isready", "-q"}, IntervalSeconds: 9, TimeoutSeconds: 8, Retries: 7, StartPeriodSeconds: 6}, image: own,
			want: &Health{Test: []string{"pg_isready", "-q"}, Interval: 9, Timeout: 8, Retries: 7, StartPeriod: 6},
		},
		"a command named NONE": {in: &agentv1.ContainerHealthCheck{Test: []string{"NONE"}}, want: &Health{Test: []string{"NONE"}, Interval: 30, Timeout: 30, Retries: 3}},
		"a shell's line": {
			in:   &agentv1.ContainerHealthCheck{Test: []string{"CMD-SHELL", "a || b"}, IntervalSeconds: 1, TimeoutSeconds: 1, Retries: 1},
			want: &Health{Test: []string{"/bin/sh", "-c", "a || b"}, Interval: 1, Timeout: 1, Retries: 1},
		},
		"new times for the image's": {
			in: &agentv1.ContainerHealthCheck{IntervalSeconds: 9, TimeoutSeconds: 8, Retries: 7}, image: own,
			want: &Health{Test: []string{"/bin/sh", "-c", "own"}, Interval: 9, Timeout: 8, Retries: 7},
		},
		"new times for nothing": {in: &agentv1.ContainerHealthCheck{IntervalSeconds: 9}},
	} {
		got, _ := json.Marshal(HealthOf(tc.in, tc.image))
		if want, _ := json.Marshal(tc.want); !bytes.Equal(got, want) {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestParseImage(t *testing.T) {
	c, err := parseImage(`[{"Id":"` + webImage + `","Digest":"sha256:cd","Created":"2026-12-01T10:00:00.5Z","Config":{"Entrypoint":["/init"],"Cmd":["x"]},
		"Healthcheck":{"Test":["CMD","curl","-f","http://localhost"],"Interval":30000000000,"Timeout":1500000000,"Retries":3}}]`)
	if err != nil || c.ID != webImage || c.Digest != "sha256:cd" || c.Created.Unix() != 1796119200 || !slices.Equal(c.Entrypoint, []string{"/init"}) ||
		c.Health.Interval != 30 || c.Health.Timeout != 2 || c.Health.Retries != 3 || len(c.Health.Test) != 4 {
		t.Errorf("%+v, %v", c, err)
	}
	for _, bad := range []string{"", "{}", "[]", "[{},{}]", `[{"Id":"--privileged"}]`} {
		if _, err := parseImage(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestErrorText(t *testing.T) {
	for in, want := range map[string]string{
		"time=\"2026\" level=warning msg=\"x\"\nError: image not known\n":                                                                                      "image not known",
		"Trying to pull x...\nError: unable to copy from source docker://r/x:1: initializing source docker://r/x:1: reading manifest 1 in r/x: unauthorized\n": "reading manifest 1 in r/x: unauthorized",
		"": "exit status 1",
	} {
		if got := errorText(in, errors.New("exit status 1")); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	limited := &Error{Args: []string{"pull"}, Text: "reading manifest: toomanyrequests: You have reached your pull rate limit"}
	if !Limited(limited) || Refused(limited) || !Refused(&Error{Args: []string{"pull"}, Text: "unauthorized"}) {
		t.Error("refusals are not told apart")
	}
}

func TestSeccomp(t *testing.T) {
	out, err := seccomp([]byte(`{"defaultAction":"SCMP_ACT_ERRNO","defaultErrnoRet":38,"syscalls":[
		{"names":["setns","bpf"],"action":"SCMP_ACT_ERRNO","errnoRet":1,"excludes":{"caps":["CAP_SYS_ADMIN"]}},
		{"names":["read","mknod","clone","clone3","unshare","setns","write"],"action":"SCMP_ACT_ALLOW"},{"names":["mknodat"],"action":"SCMP_ACT_ALLOW"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	type arg struct {
		Index, Value, ValueTwo uint64
		Op                     string
	}
	type rule struct {
		Names    []string
		Action   string
		ErrnoRet int
		Args     []arg
	}
	var p struct {
		DefaultAction   string
		DefaultErrnoRet int
		Syscalls        []rule
	}
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	want := []rule{
		{Names: []string{"bpf"}, Action: "SCMP_ACT_ERRNO", ErrnoRet: 1},
		{Names: []string{"read", "write"}, Action: "SCMP_ACT_ALLOW"},
		{Names: []string{"mknod", "mknodat", "unshare", "setns"}, Action: "SCMP_ACT_ERRNO", ErrnoRet: 1, Args: []arg{}},
		// As in Docker's own filter.
		{Names: []string{"clone"}, Action: "SCMP_ACT_ALLOW", Args: []arg{{Value: 2114060288, Op: "SCMP_CMP_MASKED_EQ"}}},
		{Names: []string{"clone3"}, Action: "SCMP_ACT_ERRNO", ErrnoRet: 38, Args: []arg{}},
	}
	if p.DefaultAction != "SCMP_ACT_ERRNO" || p.DefaultErrnoRet != 38 || !reflect.DeepEqual(p.Syscalls, want) {
		t.Errorf("%s", out)
	}
	for _, bad := range []string{"", "{}", `{"syscalls":[]}`, `{"syscalls":[{"names":["mknod"]}]}`} {
		if _, err := seccomp([]byte(bad)); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

// installer records the package manager's calls and installs Podman's files.
type installer struct {
	root  string
	calls []string
	files []string
}

func (i *installer) Run(_ context.Context, _ []string, name string, args ...string) error {
	i.calls = append(i.calls, name+" "+strings.Join(args, " "))
	if slices.Contains(args, "install") {
		for _, f := range i.files {
			if err := sysfile.Write(filepath.Join(i.root, f), []byte(`{"syscalls":[{"names":["read"]}]}`), 0o755); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestEnsure(t *testing.T) {
	for _, ubuntu := range []bool{true, false} {
		root := t.TempDir()
		pause := "/usr/libexec/podman/catatonit"
		if ubuntu {
			pause = "/usr/bin/catatonit"
		}
		i := &installer{root: root, files: []string{Program, seccompSource, pause}}
		h := &Host{Root: root, Ubuntu: ubuntu, Install: i}
		for range 2 {
			if err := h.Ensure(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		want := 1 // dnf
		if ubuntu {
			want = 2 // apt-get update, install
		}
		if len(i.calls) != want || !strings.Contains(i.calls[want-1], " podman crun") {
			t.Errorf("calls %q", i.calls)
		}
		for name, mode := range map[string]fs.FileMode{
			ConfigDir: 0o755, ConfigDir + "/containers.conf": 0o644, ConfigDir + "/seccomp.json": 0o644, pauseDir + "/pause": 0o755,
		} {
			if fi, err := os.Stat(h.path(name)); err != nil || fi.Mode().Perm() != mode {
				t.Errorf("%s: %v, %v", name, fi, err)
			}
		}
	}
	// An installation without the program that holds the network says so.
	root := t.TempDir()
	h := &Host{Root: root, Install: &installer{root: root, files: []string{Program, seccompSource}}}
	if err := h.Ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "catatonit") {
		t.Errorf("without catatonit: %v", err)
	}
}

func TestDNS(t *testing.T) {
	for out, want := range map[string]string{
		"podman version 4.9.3\n": slirpDNS, "podman version 5.8.2\n": pastaDNS, "podman version 5.3.0-rc1\n": pastaDNS, "podman version 6.0.0\n": pastaDNS,
		"podman version 5.2.5\n": "", "podman version 3.4.4\n": "", "podman\n": "", "": "",
	} {
		asked := 0
		h := &Host{Version: func(context.Context) (string, error) { asked++; return out, nil }}
		for range 2 {
			if got, err := h.DNS(context.Background()); err != nil || got != want {
				t.Errorf("%q: %q, %v", out, got, err)
			}
		}
		if asked != 1 {
			t.Errorf("asked %d times", asked)
		}
	}
}

func TestEnsureAccount(t *testing.T) {
	h := &Host{Root: t.TempDir()}
	a := alice
	if os.Geteuid() != 0 {
		a.UID = uint32(os.Getuid()) //nolint:gosec // a user's ID
	}
	for i, want := range []bool{true, false} {
		if changed, err := h.EnsureAccount(context.Background(), a); err != nil || changed != want {
			t.Fatalf("time %d: %v, %v", i, changed, err)
		}
	}
	for name, mode := range map[string]fs.FileMode{
		"/home/.innkeeper": 0o711, StoreDir: 0o711, StoreDir + "/alice": 0o700, StoreDir + "/alice/tmp": 0o700,
		RunDir: 0o711, RunDir + "/alice": 0o700, ConfigDir + "/accounts/alice/subid": 0o644, unitDir + "/innkeeper-ctr-alice.service": 0o644,
	} {
		if fi, err := os.Stat(h.path(name)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	if b, _ := os.ReadFile(h.path(ConfigDir + "/accounts/alice/subid")); string(b) != "alice:1000000000:65536\n" {
		t.Errorf("subid %q", b)
	}
	if b, _ := os.ReadFile(h.path(tmpfilesDir + "/innkeeper-containers-alice.conf")); !strings.Contains(string(b), fmt.Sprintf("d /run/innkeeper/containers/alice 0700 %d %d -\n", a.UID, a.UID)) {
		t.Errorf("tmpfiles %q", b)
	}
	// A folder in the place of the storage that is another user's is not
	// taken over.
	if os.Geteuid() == 0 {
		other := a
		other.UID++
		if _, err := h.EnsureAccount(context.Background(), other); err == nil {
			t.Error("another user's storage was taken over")
		}
	}

	if _, err := h.RemoveUnit(a.HolderUnit()); err != nil {
		t.Fatal(err)
	}
	if err := h.RemoveAccount(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{StoreDir + "/alice", RunDir + "/alice", ConfigDir + "/accounts/alice", tmpfilesDir + "/innkeeper-containers-alice.conf", unitDir + "/innkeeper-ctr-alice.service"} {
		if _, err := os.Lstat(h.path(name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", name, err)
		}
	}
	for _, name := range []string{"", "..", "a/b"} {
		if err := h.RemoveAccount(context.Background(), Account{Name: name}); err == nil {
			t.Errorf("the account %q was removed", name)
		}
	}
}

func TestCheckApp(t *testing.T) {
	good := func() *agentv1.ContainerAppSpec {
		return &agentv1.ContainerAppSpec{
			Account: "alice", Uid: 100000, Name: "shop", IdBase: 1_000_000_000, IdCount: 65536, Network: 1,
			Services: []*agentv1.ContainerServiceSpec{web(), {Name: "db", Image: "docker.io/library/postgres:16", Restart: "no"}},
		}
	}
	if err := CheckApp(good(), false); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*agentv1.ContainerAppSpec){
		"an account":         func(s *agentv1.ContainerAppSpec) { s.Account = "../x" },
		"a UID":              func(s *agentv1.ContainerAppSpec) { s.Uid = 0 },
		"an app":             func(s *agentv1.ContainerAppSpec) { s.Name = "a.b" },
		"IDs of users":       func(s *agentv1.ContainerAppSpec) { s.IdBase = 100000 },
		"IDs over the end":   func(s *agentv1.ContainerAppSpec) { s.IdBase = 1<<31 - 1 },
		"many IDs":           func(s *agentv1.ContainerAppSpec) { s.IdCount = 1 << 20 },
		"the holder's net":   func(s *agentv1.ContainerAppSpec) { s.Network = 0 },
		"no service":         func(s *agentv1.ContainerAppSpec) { s.Services = nil },
		"a service twice":    func(s *agentv1.ContainerAppSpec) { s.Services[1].Name = "web" },
		"a service's name":   func(s *agentv1.ContainerAppSpec) { s.Services[1].Name = "a/b" },
		"an option as image": func(s *agentv1.ContainerAppSpec) { s.Services[1].Image = "--privileged" },
		"an image's space":   func(s *agentv1.ContainerAppSpec) { s.Services[1].Image = "x y" },
		"a restart policy":   func(s *agentv1.ContainerAppSpec) { s.Services[1].Restart = "yes" },
		"a user":             func(s *agentv1.ContainerAppSpec) { s.Services[1].User = "-x" },
		"a host name":        func(s *agentv1.ContainerAppSpec) { s.Services[1].Hostname = "a b" },
		"a signal":           func(s *agentv1.ContainerAppSpec) { s.Services[1].StopSignal = "9 9" },
		"a capability":       func(s *agentv1.ContainerAppSpec) { s.Services[1].CapDrop = []string{"all"} },
		"an alias":           func(s *agentv1.ContainerAppSpec) { s.Services[1].Aliases = []string{"a\nb"} },
		"a dependency":       func(s *agentv1.ContainerAppSpec) { s.Services[0].DependsOn[0].Service = "x" },
		"a condition":        func(s *agentv1.ContainerAppSpec) { s.Services[0].DependsOn[0].Condition = "x" },
		"a server's port":    func(s *agentv1.ContainerAppSpec) { s.Services[0].Ports[0].Port = 443 },
		"a folder above":     func(s *agentv1.ContainerAppSpec) { s.Services[0].Mounts[0].Source = "../x" },
		"an absolute folder": func(s *agentv1.ContainerAppSpec) { s.Services[0].Mounts[0].Source = "/etc" },
		"a volume's options": func(s *agentv1.ContainerAppSpec) { s.Services[0].Mounts[1].Source = "a:b" },
		"a target's options": func(s *agentv1.ContainerAppSpec) { s.Services[0].Mounts[1].Target = "/x:suid" },
		"a mount":            func(s *agentv1.ContainerAppSpec) { s.Services[0].Mounts[1].Kind = "bind" },
		"a file":             func(s *agentv1.ContainerAppSpec) { s.Services[0].Files[0].Target = "x" },
		"a variable":         func(s *agentv1.ContainerAppSpec) { s.Services[0].Environment[0].Name = "A\nB" },
		"a NUL":              func(s *agentv1.ContainerAppSpec) { s.Services[0].Command.Values[0] = "a\x00" },
		"a sealed secret":    func(s *agentv1.ContainerAppSpec) { s.Services[0].Environment[0].Parts[0].Sealed = []byte("x") },
	} {
		s := proto.CloneOf(good())
		change(s)
		if err := CheckApp(s, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A removed app comes with its secrets sealed.
	s := good()
	s.Services[0].Environment[0].Parts[0].Sealed = []byte("x")
	if err := CheckApp(s, true); err != nil {
		t.Errorf("removed: %v", err)
	}
	if err := CheckApp(nil, false); err == nil {
		t.Error("nothing: accepted")
	}
}

// TestServer: containers reach the server itself, for mail, by an address that their
// way out can use.
func TestServer(t *testing.T) {
	for _, tc := range []struct{ version, own, want string }{
		{"podman version 4.9.3", "127.0.0.1 fe80::1 2001:db8::1 10.0.2.15 10.1.0.4 192.0.2.10 192.0.2.11", "192.0.2.10"},
		{"podman version 4.9.3", "127.0.0.1 10.0.2.15 10.1.0.4", "10.1.0.4"},
		{"podman version 4.9.3", "127.0.0.1 10.0.2.15", ""},
		{"podman version 5.8.1", "127.0.0.1", "169.254.1.2"},
	} {
		h := &Host{Version: func(context.Context) (string, error) { return tc.version, nil }}
		var own []netip.Addr
		for _, a := range strings.Fields(tc.own) {
			own = append(own, netip.MustParseAddr(a))
		}
		if got, err := h.Server(t.Context(), own); err != nil || got != tc.want {
			t.Errorf("%s with %s: %q, %v, want %q", tc.version, tc.own, got, err, tc.want)
		}
	}
}
