// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

const (
	// restartDelay, startBurst and startWindow are systemd's restart policy
	// for a service, as for processes (ADR-0025).
	restartDelay = 5 * time.Second
	startBurst   = 5
	startWindow  = 5 * time.Minute
	// defaultGrace is how long a container gets to stop, as in Compose.
	defaultGrace = 10
)

// view is what Podman sees and may do, as lines of a unit: its own storage
// and nothing else under /home, a system it cannot write to, and a passwd
// and ranges of IDs with its account alone. Podman needs its setuid helpers
// and mounts, so it runs without no_new_privs and without a filter of
// system calls; its containers have both.
func view(a Account) []string {
	return []string{
		"User=" + a.Name,
		"Group=" + a.Name,
		"Slice=" + a.slice(),
		"Delegate=yes",
		"WorkingDirectory=/",
		"UMask=0022",
		"ProtectSystem=strict",
		"ProtectHome=tmpfs",
		"BindPaths=" + a.store(),
		"ReadWritePaths=" + a.run(),
		"TemporaryFileSystem=/tmp:mode=1777 /var/tmp:mode=1777",
		"ProtectProc=invisible",
		"InaccessiblePaths=-/etc/ssh -/root -/var/lib/innkeeper",
		"BindReadOnlyPaths=" + a.config("passwd") + ":/etc/passwd " + a.config("group") + ":/etc/group " +
			a.config("subid") + ":/etc/subuid " + a.config("subid") + ":/etc/subgid",
		"Environment=" + strings.Join(environment(a), " "),
	}
}

// environment is Podman's own.
func environment(a Account) []string {
	return []string{
		"HOME=" + a.store(),
		"XDG_RUNTIME_DIR=" + a.run(),
		"TMPDIR=" + a.store() + "/tmp",
		"CONTAINERS_CONF=" + ConfigDir + "/containers.conf",
		"CONTAINERS_STORAGE_CONF=" + ConfigDir + "/storage.conf",
	}
}

const unitHeader = "# Written by innkeeper-agent (ADR-0026). Changes here are overwritten.\n"

// holderUnit runs a small container that never ends. Podman makes the
// network that an account's containers share with the first of them, and
// takes it down with the last: this one is both, so that no service's end
// takes the others' network with it.
func holderUnit(a Account) string {
	args := []string{
		"run", "--detach", "--rm", "--replace", "--name", holderName, "--network", holderNetwork,
		"--cgroups=split", "--sdnotify=ignore", "--log-driver=passthrough", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--no-hosts", "--rootfs", pauseDir + ":O", "/pause", "-P",
	}
	return unitHeader + fmt.Sprintf(`[Unit]
Description=Innkeeper: the network of the containers of %s
After=network.target

[Service]
Type=notify
NotifyAccess=all
ExecStartPre=%[5]s
ExecStart=%[2]s
ExecStop=%[3]s stop --ignore --time 2 %[4]s
ExecStopPost=-%[3]s rm --force --ignore %[4]s
Restart=always
RestartSec=1
KillMode=mixed
TimeoutStopSec=20
%[6]s

[Install]
WantedBy=multi-user.target
`, a.Name, launchCommand(holderName, args), Program, holderName, helper("hold", a.Name, strconv.FormatUint(uint64(a.UID), 10)), strings.Join(view(a), "\n"))
}

// helper is a unit's step that this agent does as root, outside the unit's
// view. systemd gives such a step a mount namespace of its own too, whose
// mounts nothing else sees: it enters the server's.
func helper(args ...string) string {
	return "+" + nsenterProgram + " --mount=/proc/1/ns/mnt -- " + agentProgram + " container " + strings.Join(args, " ")
}

// Service is a service of an app, ready to be written as a unit.
type Service struct {
	Account Account
	App     string
	Network uint32
	Spec    *agentv1.ContainerServiceSpec
	// Host is the last number of its address.
	Host uint32
	// Image is what its image says that the unit needs.
	Image ImageConfig
	// Secrets are its variables that go to Podman as secrets of its own; see
	// splitEnvironment.
	Secrets []string
	// Limits is whether the server's cgroups can limit a container.
	Limits bool
	// SELinux is whether folders need a label for containers.
	SELinux bool
	// DNS is a name server that the container must be told of, or "".
	DNS string
	// PortsUnit guards the services' ports; units with ports need it.
	PortsUnit string
}

// Unit is the name of the service's unit.
func (s Service) Unit() string { return ServiceUnit(s.Account.Name, s.App, s.Spec.GetName()) }

// secretName is the name of a variable that Podman keeps as a secret.
func secretName(app, service string, i int) string {
	return ContainerName(app, service) + ".env" + strconv.Itoa(i)
}

// UnitFile is the service's unit. What people wrote is in the arguments of
// podman run alone, each quoted; the environment is in files that only root
// reads.
func (s Service) UnitFile() string {
	spec, name := s.Spec, ContainerName(s.App, s.Spec.GetName())
	grace := spec.GetStopGraceSeconds()
	if grace == 0 {
		grace = defaultGrace
	}
	needs, after := []string{s.Account.HolderUnit()}, []string{"network.target", s.Account.HolderUnit()}
	if len(spec.GetPorts()) > 0 {
		needs, after = append(needs, s.PortsUnit), append(after, s.PortsUnit)
	}
	// The order alone, which also holds when they stop: the agent's prepare
	// waits for what each depends on.
	for _, d := range spec.GetDependsOn() {
		after = append(after, ServiceUnit(s.Account.Name, s.App, d.GetService()))
	}
	var b strings.Builder
	b.WriteString(unitHeader)
	// Podman gets the image's ID, which says little to people.
	fmt.Fprintf(&b, "# Image: %s\n", spec.GetImage())
	fmt.Fprintf(&b, "[Unit]\nDescription=Innkeeper: the service %s of the container app %s of %s\n", spec.GetName(), s.App, s.Account.Name)
	fmt.Fprintf(&b, "Requires=%s\nAfter=%s\n", strings.Join(needs, " "), strings.Join(after, " "))
	fmt.Fprintf(&b, "StartLimitIntervalSec=%d\nStartLimitBurst=%d\n\n", int(startWindow.Seconds()), startBurst)
	b.WriteString("[Service]\nType=notify\nNotifyAccess=all\n")
	fmt.Fprintf(&b, "SyslogIdentifier=%s\n", spec.GetName())
	// Root opens and mounts the folders, and hands over the environment,
	// which goes again once the container runs.
	step := func(verb string) string { return helper(verb, s.Account.Name, s.App, spec.GetName()) }
	fmt.Fprintf(&b, "ExecStartPre=%s\n", step("prepare"))
	fmt.Fprintf(&b, "ExecStartPre=-%s\n", s.freeCommand())
	for i := range s.Secrets {
		// Podman 4.9's --replace fails when there is none.
		name := secretName(s.App, spec.GetName(), i)
		fmt.Fprintf(&b, "ExecStartPre=-%s secret rm --ignore %s\n", Program, name)
		fmt.Fprintf(&b, "ExecStartPre=%s secret create %s %s/env%d\n", Program, name, mountsOf(s.Account.Name, s.App, spec.GetName()), i)
	}
	fmt.Fprintf(&b, "ExecStart=%s\nExecStartPost=%s\n", s.command(), step("started"))
	fmt.Fprintf(&b, "ExecStop=%s stop --ignore --time %d %s\n", Program, grace, name)
	fmt.Fprintf(&b, "ExecStopPost=-%s rm --force --ignore %s\n", Program, name)
	for i := range s.Secrets {
		fmt.Fprintf(&b, "ExecStopPost=-%s secret rm --ignore %s\n", Program, secretName(s.App, spec.GetName(), i))
	}
	fmt.Fprintf(&b, "ExecStopPost=%s\n", step("clean"))
	fmt.Fprintf(&b, "Restart=%s\nRestartSec=%d\n", spec.GetRestart(), int(restartDelay.Seconds()))
	// 143 is a container ended by systemd's stop. Waiting for another
	// service has no end of its own.
	fmt.Fprintf(&b, "EnvironmentFile=%s\n", wordsPath(s.Account.Name, s.App, spec.GetName()))
	// Podman prints IDs, which are no part of the service's log. What goes
	// wrong is on the standard error, and the container's own lines go to the
	// journal by themselves.
	b.WriteString("StandardOutput=null\nStandardError=journal\n")
	fmt.Fprintf(&b, "SuccessExitStatus=143\nTimeoutStartSec=infinity\nTimeoutStopSec=%d\nKillMode=mixed\n", grace+20)
	b.WriteString(strings.Join(view(s.Account), "\n"))
	b.WriteString("\n\n[Install]\nWantedBy=multi-user.target\n")
	return b.String()
}

// arguments are those of podman.
func (s Service) arguments() []string {
	spec := s.Spec
	args := []string{
		"run", "--detach", "--rm", "--replace", "--pull=never",
		"--name", ContainerName(s.App, spec.GetName()),
		"--cgroups=split", "--sdnotify=ignore", // launch tells systemd
		// The output is a pipe, and conmon passes it on to the journal. The
		// journal's own socket (passthrough) would do without it, but no
		// program can open that again by the name /dev/stderr, to which
		// nginx's, Apache's and many other images link their log files.
		"--log-driver=journald",
		"--security-opt", "no-new-privileges",
		"--http-proxy=false", // the server's proxy is not the app's
		"--no-healthcheck",   // the agent checks
		"--network", NetworkName(s.App), "--ip", address(s.Network, s.Host),
		"--hostname", s.hostname(),
	}
	if s.DNS != "" {
		args = append(args, "--dns", s.DNS)
	}
	mounts := mountsOf(s.Account.Name, s.App, spec.GetName())
	args = append(args, "--no-hosts", "--volume", mounts+"/hosts:/etc/hosts:ro")
	args = append(args, "--env-file", mounts+"/env")
	for i, name := range s.Secrets {
		args = append(args, "--secret", fmt.Sprintf("%s,type=env,target=%s", secretName(s.App, spec.GetName(), i), name))
	}
	for _, p := range spec.GetPorts() {
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1:%d:%d", p.GetPort(), p.GetContainerPort()))
	}
	args = append(args, s.mountArguments(mounts)...)
	for i, f := range spec.GetFiles() {
		args = append(args, "--volume", fmt.Sprintf("%s/file%d:%s:ro", mounts, i, f.GetTarget()))
	}
	if u := spec.GetUser(); u != "" {
		args = append(args, "--user", u)
	}
	if d := spec.GetWorkingDir(); d != "" {
		args = append(args, "--workdir", d)
	}
	if spec.GetInit() {
		args = append(args, "--init")
	}
	if spec.GetReadOnly() {
		// Podman would add writable folders of its own, which Docker does
		// not.
		args = append(args, "--read-only", "--read-only-tmpfs=false")
	}
	if n := spec.GetShmSizeBytes(); n > 0 {
		args = append(args, "--shm-size", strconv.FormatUint(n, 10)+"b")
	}
	if sig := spec.GetStopSignal(); sig != "" {
		args = append(args, "--stop-signal", sig)
	}
	for _, c := range spec.GetCapDrop() {
		args = append(args, "--cap-drop", c)
	}
	if s.Limits {
		// The container's own, which programs in it can read.
		if m := spec.GetMemoryMaxBytes(); m > 0 {
			args = append(args, "--memory", strconv.FormatUint(m, 10)+"b")
		}
		if n := spec.GetTasksMax(); n > 0 {
			args = append(args, "--pids-limit", strconv.FormatUint(uint64(n), 10))
		}
	}
	return args
}

// command is the unit's command line. Every account may read a unit, also
// through systemd itself, and people write tokens in commands: what the
// container runs is in a file that only root reads (wordsFile), as variables
// that systemd puts in as it starts podman.
func (s Service) command() string {
	line := launchCommand(ContainerName(s.App, s.Spec.GetName()), s.arguments())
	entrypoint, words := s.program()
	if entrypoint != nil {
		line += " --entrypoint ${" + wordName(-1) + "}"
	}
	// By its ID: the image stays the same whatever its name means by now.
	line += " " + s.Image.ID
	for i := range words {
		line += " ${" + wordName(i) + "}"
	}
	return line
}

// wordName is the variable of a word of the command, or, for -1, of the
// entry point.
func wordName(i int) string {
	if i < 0 {
		return "INNKEEPER_ENTRYPOINT"
	}
	return "INNKEEPER_WORD_" + strconv.Itoa(i)
}

// wordsFile is what the container runs, as systemd reads variables.
func (s Service) wordsFile() []byte {
	var b strings.Builder
	set := func(i int, value string) {
		b.WriteString(wordName(i) + `="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(value) + "\"\n")
	}
	entrypoint, words := s.program()
	if entrypoint != nil {
		set(-1, *entrypoint)
	}
	for i, w := range words {
		set(i, w)
	}
	return []byte(b.String())
}

func wordsPath(acct, app, service string) string {
	return filepath.Join(appDir(acct, app), service+".words")
}

func (s Service) hostname() string {
	if h := s.Spec.GetHostname(); h != "" {
		return h
	}
	return s.Spec.GetName()
}

func (s Service) mountArguments(mounts string) []string {
	var args []string
	folder := 0
	for _, m := range s.Spec.GetMounts() {
		var options []string
		if m.GetReadOnly() {
			options = append(options, "ro")
		}
		switch m.GetKind() {
		case "tmpfs":
			options = append(options, "mode=1777")
			if n := m.GetSizeBytes(); n > 0 {
				options = append(options, "size="+strconv.FormatUint(n, 10))
			}
			args = append(args, "--tmpfs", m.GetTarget()+":"+strings.Join(options, ","))
			continue
		case "volume":
			options = append([]string{VolumeName(s.App, m.GetSource()), m.GetTarget()}, options...)
		case "folder":
			if s.SELinux {
				options = append(options, "z")
			}
			v := fmt.Sprintf("%s/folder%d:%s", mounts, folder, m.GetTarget())
			folder++
			if len(options) > 0 {
				v += ":" + strings.Join(options, ",")
			}
			args = append(args, "--volume", v)
			continue
		}
		args = append(args, "--volume", strings.Join(options, ":"))
	}
	return args
}

// program is what the container runs: the entry point, nil for the image's
// own, and the words after the image's name. As in Compose, an entry point
// of the service's own drops the image's command, and an empty command
// clears it.
func (s Service) program() (*string, []string) {
	command := s.Spec.GetCommand()
	if ep := s.Spec.GetEntrypoint(); ep != nil {
		return jsonWords(ep.GetValues()), command.GetValues()
	}
	if command != nil && len(command.GetValues()) == 0 && len(s.Image.Entrypoint) > 0 {
		// Without words, podman takes the image's command: naming the
		// image's entry point drops it.
		return jsonWords(s.Image.Entrypoint), nil
	}
	return nil, command.GetValues()
}

// jsonWords writes words as podman's --entrypoint takes them.
func jsonWords(words []string) *string {
	s := ""
	if len(words) > 0 {
		b, _ := json.Marshal(words) // strings always marshal
		s = string(b)
	}
	return &s
}

// imageRef is an image's name as podman takes it: a name with both a tag and
// a digest means the digest.
func imageRef(image string) string {
	name, digest, ok := strings.Cut(image, "@")
	if !ok {
		return image
	}
	if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
		name = name[:i]
	}
	return name + "@" + digest
}

// command is Podman's command line for a unit.
func command(args []string) string { return commandLine(append([]string{Program}, args...)) }

// launchCommand is the command line that starts a unit's container, with the
// arguments of podman run: see launch.
func launchCommand(container string, args []string) string {
	return commandLine(append([]string{agentProgram, "container", "run", container}, args...))
}

func commandLine(args []string) string {
	words := make([]string, 0, len(args))
	for _, a := range args {
		words = append(words, quote(a))
	}
	return strings.Join(words, " ")
}

// quote writes an argument for a unit's command line, where a dollar sign, a
// percent sign, quotes, backslashes and line breaks have a meaning.
func quote(arg string) string {
	if arg != "" && !strings.ContainsFunc(arg, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=,@+", r)
	}) {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(arg); i++ {
		switch c := arg[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '$' || c == '%':
			b.WriteByte(c)
			b.WriteByte(c)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// variables are a container's environment, joined from its parts.
func variables(spec *agentv1.ContainerServiceSpec) [][2]string {
	out := make([][2]string, 0, len(spec.GetEnvironment()))
	for _, v := range spec.GetEnvironment() {
		var value strings.Builder
		for _, p := range v.GetParts() {
			value.WriteString(p.GetValue())
		}
		out = append(out, [2]string{v.GetName(), value.String()})
	}
	return out
}

// maxLine is the longest value that podman reads from a file of variables,
// with room for the name.
const maxLine = 60_000

// splitEnvironment writes the environment as podman reads it from a file:
// one variable per line, exactly as it is. A value with a line break, or a
// very long one, cannot be in it: Podman gets those as secrets of its own.
// They do not go through Podman's own environment, where a name such as
// CONTAINERS_CONF would change what Podman does.
func splitEnvironment(spec *agentv1.ContainerServiceSpec) (file []byte, secrets [][2]string) {
	var b strings.Builder
	for _, v := range variables(spec) {
		if strings.ContainsAny(v[1], "\n\r") || len(v[1]) > maxLine {
			secrets = append(secrets, v)
			continue
		}
		b.WriteString(v[0] + "=" + v[1] + "\n")
	}
	slices.SortFunc(secrets, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return []byte(b.String()), secrets
}
