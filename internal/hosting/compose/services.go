// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/distribution/reference"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

const (
	// maxGrace is the longest time a service may take to stop.
	maxGrace = 5 * time.Minute
	// maxCheckTime is the longest time in a health check.
	maxCheckTime = 24 * time.Hour
	// minMemory is the smallest memory limit.
	minMemory = 16 << 20
	// maxID is the highest user or group in a container.
	maxID = container.IDCount - 1
)

var (
	serviceRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$`)
	variableRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
	userRE     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	signalRE   = regexp.MustCompile(`^(SIG)?[A-Z][A-Z0-9]{1,9}([+-][0-9]{1,2})?$|^[1-9][0-9]?$`)
	capRE      = regexp.MustCompile(`^[A-Z][A-Z_]{1,30}$`)
)

// translate turns the file's services into what the server runs.
func (r *reader) translate(p *types.Project) {
	if len(p.Services)+len(p.DisabledServices) == 0 {
		r.refuse("", "services", "the file has no services")
		return
	}
	left := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(p.DisabledServices)) {
		left[name] = true
		r.ignore(name, "profiles", "the service is left out, as its profiles are not turned on")
	}
	if len(p.Services) == 0 {
		r.refuse("", "services", "every service has profiles, so none would run")
		return
	}
	if len(p.Services) > container.MaxServices {
		r.refuse("", "services", fmt.Sprintf("an app may have %d services", container.MaxServices))
		return
	}
	volumes := map[string]bool{}
	ports := 0
	for _, name := range slices.Sorted(maps.Keys(p.Services)) {
		if !serviceRE.MatchString(name) {
			r.refuse(name, "", "a service's name has lowercase letters, digits, hyphens, underscores and dots, up to 63 of them, and starts and ends with a letter or digit")
			continue
		}
		s := &service{reader: r, name: name, in: p.Services[name], out: &agentv1.ContainerServiceSpec{Name: name}, targets: map[string]bool{}}
		s.translate(p)
		ports += len(s.out.GetPorts())
		for _, m := range s.out.GetMounts() {
			if m.GetKind() == "volume" {
				volumes[m.GetSource()] = true
			}
		}
		r.out.Services = append(r.out.Services, s.out)
	}
	if ports > container.MaxPorts {
		r.refuse("", "ports", fmt.Sprintf("an app may have %d ports; its services have %d", container.MaxPorts, ports))
	}
	r.out.Volumes = slices.Sorted(maps.Keys(volumes))
	r.connect(p, left)
}

// connect checks what services say of each other: the order they start in,
// and the names they are found by.
func (r *reader) connect(p *types.Project, left map[string]bool) {
	byName := map[string]*agentv1.ContainerServiceSpec{}
	for _, s := range r.out.Services {
		byName[s.GetName()] = s
	}
	names := map[string]string{}
	for name := range byName {
		names[name] = name
	}
	alias := func(service, of, name, key string) {
		name = strings.ToLower(name)
		switch owner, taken := names[name]; {
		case !serviceRE.MatchString(name):
			r.refuse(service, key, "the name "+strconv.Quote(name)+" is not valid")
		case taken && owner != of:
			r.refuse(service, key, fmt.Sprintf("the name %s is taken by the service %s", name, owner))
		case !taken:
			names[name] = of
			byName[of].Aliases = append(byName[of].Aliases, name)
		}
	}
	for _, s := range r.out.Services {
		in := p.Services[s.GetName()]
		for _, network := range slices.Sorted(maps.Keys(in.Networks)) {
			if n := in.Networks[network]; n != nil {
				for _, a := range n.Aliases {
					alias(s.GetName(), s.GetName(), a, "networks")
				}
			}
		}
		for _, link := range in.Links {
			target, as, ok := strings.Cut(link, ":")
			if byName[target] == nil {
				r.refuse(s.GetName(), "links", "there is no service "+target)
				continue
			}
			if ok {
				alias(s.GetName(), target, as, "links")
			}
			if in.DependsOn == nil {
				in.DependsOn = types.DependsOnConfig{}
			}
			if _, ok := in.DependsOn[target]; !ok {
				in.DependsOn[target] = types.ServiceDependency{Condition: types.ServiceConditionStarted, Required: true}
			}
		}
		for _, on := range slices.Sorted(maps.Keys(in.DependsOn)) {
			d := in.DependsOn[on]
			target := byName[on]
			switch {
			case target == nil && !d.Required:
				continue
			case target == nil && left[on]:
				r.refuse(s.GetName(), "depends_on", "the service "+on+" is left out, as its profiles are not turned on")
				continue
			case target == nil:
				r.refuse(s.GetName(), "depends_on", "there is no service "+on)
				continue
			}
			dep := &agentv1.ContainerDependency{Service: on, Condition: "started"}
			switch d.Condition {
			case "", types.ServiceConditionStarted:
			case types.ServiceConditionHealthy:
				dep.Condition = "healthy"
				if target.GetHealthCheck().GetDisabled() {
					r.refuse(s.GetName(), "depends_on", "the service "+on+" can never be healthy: its health check is off")
				}
			case types.ServiceConditionCompletedSuccessfully:
				dep.Condition = "completed"
				if target.GetRestart() == "always" {
					r.refuse(s.GetName(), "depends_on", "the service "+on+" never completes: it is always started again")
				}
			default:
				r.refuse(s.GetName(), "depends_on", "the condition "+strconv.Quote(d.Condition)+" is not known")
			}
			s.DependsOn = append(s.DependsOn, dep)
		}
	}
	// A circle would never start.
	const visiting, done = 1, 2
	state := map[string]int{}
	var visit func(name string) bool
	visit = func(name string) bool {
		switch state[name] {
		case visiting:
			return false
		case done:
			return true
		}
		state[name] = visiting
		for _, d := range byName[name].GetDependsOn() {
			if !visit(d.GetService()) {
				return false
			}
		}
		state[name] = done
		return true
	}
	for _, s := range r.out.Services {
		if !visit(s.GetName()) {
			r.refuse(s.GetName(), "depends_on", "the services wait for each other in a circle")
			return
		}
	}
}

// service translates one service.
type service struct {
	*reader
	name string
	in   types.ServiceConfig
	out  *agentv1.ContainerServiceSpec
	// targets are the paths in the container that something is mounted at.
	targets map[string]bool
}

func (s *service) refuse(key, msg string) { s.reader.refuse(s.name, key, msg) }

func (s *service) ignore(key, msg string) { s.reader.ignore(s.name, key, msg) }

func (s *service) translate(p *types.Project) {
	s.image()
	s.out.Entrypoint = s.words("entrypoint", s.in.Entrypoint)
	s.out.Command = s.words("command", s.in.Command)
	s.environment()
	s.ports()
	s.mounts(p)
	s.configs(p)
	s.healthCheck()
	s.runs()
	s.restart()
	s.limits()
	s.namespaces()
}

func (s *service) image() {
	if s.in.Image == "" {
		if s.in.Build == nil { // build has its own refusal
			s.refuse("image", "give an image, such as postgres:16")
		}
		return
	}
	named, err := reference.ParseNormalizedNamed(s.in.Image)
	if err != nil || len(s.in.Image) > 512 {
		s.refuse("image", strconv.Quote(s.in.Image)+" is not an image's name")
		return
	}
	s.out.Image = reference.TagNameOnly(named).String()
}

// words are a command or an entry point; nil for the image's own.
func (s *service) words(key string, words types.ShellCommand) *agentv1.StringList {
	if words == nil {
		return nil
	}
	if slices.ContainsFunc(words, hasNUL) {
		s.refuse(key, "it has a NUL character")
		return nil
	}
	return &agentv1.StringList{Values: slices.Clone([]string(words))}
}

func hasNUL(s string) bool { return strings.ContainsRune(s, 0) }

func (s *service) environment() {
	for _, name := range slices.Sorted(maps.Keys(s.in.Environment)) {
		if s.marked(name) {
			continue // refused already
		}
		if !variableRE.MatchString(name) {
			s.refuse("environment", strconv.Quote(name)+" is not a variable's name")
			continue
		}
		var value string
		if v := s.in.Environment[name]; v != nil {
			value = *v
		} else {
			// "NAME" alone takes the app's variable of that name, and is left
			// out without one.
			s.uses(name, "", false)
			v, ok := s.value(name)
			if !ok {
				s.ignore("environment", "the app has no variable "+name+", so the service does not get it")
				continue
			}
			value = v
		}
		if hasNUL(value) || len(value) > 2*container.MaxValue {
			s.refuse("environment", "the value of "+name+" is longer than 64 KiB, or has a NUL character")
			continue
		}
		s.out.Environment = append(s.out.Environment, &agentv1.ContainerVariable{Name: name, Parts: s.parts(value)})
	}
}

func (s *service) ports() {
	seen := map[uint32]bool{}
	add := func(key string, port uint32, protocol string) {
		switch {
		case protocol != "" && protocol != "tcp":
			s.refuse(key, fmt.Sprintf("the port %d/%s: only TCP ports can be reached", port, protocol))
		case port == 0 || port > math.MaxUint16:
			s.refuse(key, fmt.Sprintf("%d is not a port", port))
		case !seen[port]:
			seen[port] = true
			s.out.Ports = append(s.out.Ports, &agentv1.ContainerPort{ContainerPort: port})
		}
	}
	for _, p := range s.in.Ports {
		if p.Published != "" || p.HostIP != "" {
			s.ignore("ports", "the server's own ports are not opened: Innkeeper gives each of the service's ports one on the server's loopback")
		}
		add("ports", p.Target, p.Protocol)
	}
	for _, e := range s.in.Expose {
		ports, protocol, _ := strings.Cut(e, "/")
		first, last, isRange := strings.Cut(ports, "-")
		if !isRange {
			last = first
		}
		from, err1 := strconv.ParseUint(first, 10, 16)
		to, err2 := strconv.ParseUint(last, 10, 16)
		if err1 != nil || err2 != nil || from > to {
			s.refuse("expose", strconv.Quote(e)+" is not a port")
			continue
		}
		for port := from; port <= to; port++ {
			add("expose", uint32(port), protocol) //nolint:gosec // 16 bits
		}
	}
	slices.SortFunc(s.out.Ports, func(a, b *agentv1.ContainerPort) int {
		return cmp.Compare(a.GetContainerPort(), b.GetContainerPort())
	})
}

// target checks a path in the container that something is mounted at.
func (s *service) target(key, target string) (string, bool) {
	clean := path.Clean(target)
	switch {
	case !path.IsAbs(target) || len(target) > 1024 || strings.ContainsAny(target, ":,") || strings.ContainsFunc(target, unicode.IsControl):
		s.refuse(key, strconv.Quote(target)+" is not an absolute path in the container; it may not have colons or commas")
	case clean == "/":
		s.refuse(key, "nothing can be mounted over the whole container")
	case s.targets[clean]:
		s.refuse(key, "two things are mounted at "+clean)
	default:
		s.targets[clean] = true
		return clean, true
	}
	return "", false
}

func (s *service) mounts(p *types.Project) {
	for _, v := range s.in.Volumes {
		m := &agentv1.ContainerMount{ReadOnly: v.ReadOnly}
		var ok bool
		if m.Target, ok = s.target("volumes", v.Target); !ok {
			continue
		}
		if v.Consistency != "" {
			s.ignore("volumes", "consistency is for Docker Desktop")
		}
		switch v.Type {
		case types.VolumeTypeVolume:
			m.Kind, m.Source = "volume", v.Source
			if _, declared := p.Volumes[v.Source]; !declared {
				if v.Source == "" {
					s.refuse("volumes", "give the volume at "+m.Target+" a name, so that its data is kept: such as data:"+m.Target+", with data under the file's volumes")
				} else {
					s.refuse("volumes", "the volume "+v.Source+" is not under the file's volumes")
				}
				continue
			}
			if !userRE.MatchString(v.Source) {
				s.refuse("volumes", strconv.Quote(v.Source)+" is not a volume's name")
				continue
			}
			if v.Volume != nil && (v.Volume.NoCopy || v.Volume.Subpath != "") {
				s.refuse("volumes", "nocopy and subpath are not offered")
				continue
			}
		case types.VolumeTypeBind:
			folder, msg := appFolder(v.Source)
			if msg != "" {
				s.refuse("volumes", msg)
				continue
			}
			m.Kind, m.Source = "folder", folder
			if b := v.Bind; b != nil {
				if b.SELinux != "" {
					s.ignore("volumes", "Innkeeper sets SELinux's labels itself")
				}
				if b.Propagation != "" && b.Propagation != types.PropagationRPrivate && b.Propagation != types.PropagationPrivate || b.Recursive != "" {
					s.refuse("volumes", "propagation and recursive are not offered")
					continue
				}
			}
		case types.VolumeTypeTmpfs:
			m.Kind = "tmpfs"
			if v.Tmpfs != nil {
				m.SizeBytes = bytes(v.Tmpfs.Size)
			}
		default:
			s.refuse("volumes", "mounts of the type "+strconv.Quote(v.Type)+" are not offered")
			continue
		}
		s.out.Mounts = append(s.out.Mounts, m)
	}
	for _, t := range s.in.Tmpfs {
		target, options, _ := strings.Cut(t, ":")
		m := &agentv1.ContainerMount{Kind: "tmpfs"}
		var ok bool
		if m.Target, ok = s.target("tmpfs", target); !ok {
			continue
		}
		for o := range strings.SplitSeq(options, ",") {
			switch k, v, _ := strings.Cut(o, "="); k {
			case "size":
				var size types.UnitBytes
				if err := size.DecodeMapstructure(v); err != nil || size < 0 {
					s.refuse("tmpfs", strconv.Quote(v)+" is not a size, such as 64m")
				}
				m.SizeBytes = bytes(size)
			case "ro":
				m.ReadOnly = true
			}
		}
		s.out.Mounts = append(s.out.Mounts, m)
	}
	slices.SortFunc(s.out.Mounts, func(a, b *agentv1.ContainerMount) int { return cmp.Compare(a.GetTarget(), b.GetTarget()) })
}

// appFolder checks the source of a folder mount and returns it from the
// app's folder, or why it is refused.
func appFolder(source string) (folder, refusal string) {
	clean := path.Clean(source)
	switch {
	case strings.HasSuffix(clean, "/docker.sock") || strings.HasSuffix(clean, "/podman.sock"):
		return "", "containers get no access to what runs them: who holds " + path.Base(clean) + " can run anything"
	case path.IsAbs(source) || strings.HasPrefix(source, "~") || clean == ".." || strings.HasPrefix(clean, "../"):
		return "", source + " is outside the app's folder: use a path that starts with ./, which is ~/containers/<app> in the project's home, or a named volume"
	case source == "" || len(source) > 1024 || strings.ContainsAny(source, ":,\\") || strings.ContainsFunc(source, unicode.IsControl):
		return "", strconv.Quote(source) + " is not a path that can be mounted; it may not have colons, commas or backslashes"
	case clean == ".":
		return "", ""
	}
	return clean, ""
}

func bytes(n types.UnitBytes) uint64 { return uint64(max(n, 0)) } //nolint:gosec // not negative

func (s *service) configs(p *types.Project) {
	for _, c := range s.in.Configs {
		config, ok := p.Configs[c.Source]
		if !ok {
			s.refuse("configs", "the config "+c.Source+" is not under the file's configs")
			continue
		}
		if c.UID != "" || c.GID != "" {
			s.refuse("configs", "uid and gid are not offered: the file belongs to the container's root, and mode says who may read it")
		}
		f := &agentv1.ContainerFile{Content: config.Content, Mode: 0o444}
		if f.Target, ok = s.target("configs", cmp.Or(c.Target, "/"+c.Source)); !ok {
			continue
		}
		if c.Mode != nil {
			f.Mode = uint32(*c.Mode) & 0o777 //nolint:gosec // nine bits
		}
		s.out.Files = append(s.out.Files, f)
	}
}

// seconds rounds a time up to whole seconds, within a limit.
func seconds(d *types.Duration, limit time.Duration) (uint32, error) {
	if d == nil {
		return 0, nil
	}
	t := time.Duration(*d)
	if t < 0 || t > limit {
		return 0, errors.New("a time here is at most " + strings.TrimSuffix(strings.TrimSuffix(limit.String(), "0s"), "0m"))
	}
	return uint32((t + time.Second - 1) / time.Second), nil //nolint:gosec // at most a day
}

func (s *service) healthCheck() {
	in := s.in.HealthCheck
	if in == nil {
		return
	}
	out := &agentv1.ContainerHealthCheck{IntervalSeconds: 30, TimeoutSeconds: 30, Retries: 3}
	if in.Disable || (len(in.Test) > 0 && in.Test[0] == "NONE") {
		s.out.HealthCheck = &agentv1.ContainerHealthCheck{Disabled: true}
		return
	}
	if len(in.Test) > 0 {
		switch in.Test[0] {
		case "CMD":
			out.Test = slices.Clone([]string(in.Test[1:]))
		case "CMD-SHELL":
			out.Test = slices.Clone([]string(in.Test))
		}
		if len(out.Test) == 0 || (in.Test[0] == "CMD-SHELL" && len(in.Test) != 2) || slices.ContainsFunc(in.Test, hasNUL) {
			s.refuse("healthcheck", `test is a command, or a list that starts with "CMD" or "CMD-SHELL"`)
			return
		}
	}
	for _, t := range []struct {
		in  *types.Duration
		out *uint32
	}{{in.Interval, &out.IntervalSeconds}, {in.Timeout, &out.TimeoutSeconds}, {in.StartPeriod, &out.StartPeriodSeconds}} {
		v, err := seconds(t.in, maxCheckTime)
		if err != nil {
			s.refuse("healthcheck", err.Error())
		} else if v > 0 {
			*t.out = v
		}
	}
	if in.Retries != nil && *in.Retries > 0 {
		out.Retries = uint32(min(*in.Retries, 1000)) //nolint:gosec // at most 1000
	}
	if in.StartInterval != nil {
		s.ignore("healthcheck", "start_interval: the interval is the same from the start")
	}
	s.out.HealthCheck = out
}

// runs translates how the container's process runs.
func (s *service) runs() {
	if u := s.in.User; u != "" {
		user, group, hasGroup := strings.Cut(u, ":")
		if !validID(user) || (hasGroup && !validID(group)) {
			s.refuse("user", strconv.Quote(u)+" is not a user, with a group after a colon if you like; numbers go up to "+strconv.Itoa(maxID))
		}
		s.out.User = u
	}
	if d := s.in.WorkingDir; d != "" {
		if !path.IsAbs(d) || len(d) > 1024 || strings.ContainsFunc(d, unicode.IsControl) {
			s.refuse("working_dir", strconv.Quote(d)+" is not an absolute path in the container")
		}
		s.out.WorkingDir = path.Clean(d)
	}
	if h := s.in.Hostname; h != "" {
		if !serviceRE.MatchString(strings.ToLower(h)) {
			s.refuse("hostname", strconv.Quote(h)+" is not a host's name")
		}
		s.out.Hostname = h
	}
	s.out.Init = s.in.Init != nil && *s.in.Init
	s.out.ReadOnly = s.in.ReadOnly
	s.out.ShmSizeBytes = bytes(s.in.ShmSize)
	if sig := s.in.StopSignal; sig != "" {
		if !signalRE.MatchString(sig) {
			s.refuse("stop_signal", strconv.Quote(sig)+" is not a signal, such as SIGINT")
		}
		s.out.StopSignal = sig
	}
	grace, err := seconds(s.in.StopGracePeriod, maxGrace)
	if err != nil {
		s.refuse("stop_grace_period", err.Error())
	}
	s.out.StopGraceSeconds = grace
	for _, c := range s.in.CapDrop {
		c = strings.TrimPrefix(strings.ToUpper(c), "CAP_")
		if !capRE.MatchString(c) {
			s.refuse("cap_drop", strconv.Quote(c)+" is not a capability, such as NET_RAW")
			continue
		}
		s.out.CapDrop = append(s.out.CapDrop, c)
	}
}

// validID reports whether a user or a group, by name or number, can be in a
// container.
func validID(id string) bool {
	if n, err := strconv.ParseUint(id, 10, 64); err == nil {
		return n <= maxID
	}
	return userRE.MatchString(id) && strings.Trim(id, "0123456789") != ""
}

// restart translates when the service is started again. The deploy
// section's policy counts first, as in Compose.
func (s *service) restart() {
	key, policy := "restart", s.in.Restart
	if d := s.in.Deploy; d != nil && d.RestartPolicy != nil {
		key = "deploy.restart_policy"
		p := d.RestartPolicy
		switch p.Condition {
		case "any", "":
			policy = "always"
		case "none":
			policy = "no"
		default:
			policy = p.Condition
		}
		if p.Delay != nil || p.Window != nil || p.MaxAttempts != nil {
			s.ignore(key, "Innkeeper decides how often, and how soon, a service that fails is started again")
		}
	}
	name, retries, _ := strings.Cut(policy, ":")
	switch name {
	case "":
		s.out.Restart = "on-failure"
	case "no", "always":
		s.out.Restart = name
	case "unless-stopped":
		s.out.Restart = "always"
	case "on-failure":
		s.out.Restart = name
		if retries != "" && key == "restart" {
			s.ignore(key, "Innkeeper decides how often a service that fails is started again")
		}
	default:
		s.refuse(key, strconv.Quote(policy)+" is not a restart policy, such as unless-stopped")
	}
}

func (s *service) limits() {
	memory, pids := int64(s.in.MemLimit), s.in.PidsLimit
	if d := s.in.Deploy; d != nil {
		if d.Mode != "" && d.Mode != "replicated" && d.Mode != "global" {
			s.refuse("deploy.mode", strconv.Quote(d.Mode)+" is not offered: each service is one container")
		}
		if d.Replicas != nil && *d.Replicas != 1 {
			s.refuse("deploy.replicas", "each service is one container")
		}
		if l := d.Resources.Limits; l != nil {
			memory, pids = cmp.Or(int64(l.MemoryBytes), memory), cmp.Or(l.Pids, pids)
			if l.NanoCPUs != 0 {
				s.ignore("deploy.resources.limits.cpus", cpu)
			}
			if len(l.Devices) > 0 || len(l.GenericResources) > 0 {
				s.refuse("deploy.resources.limits", devices)
			}
		}
		if v := d.Resources.Reservations; v != nil {
			if len(v.Devices) > 0 || len(v.GenericResources) > 0 {
				s.refuse("deploy.resources.reservations", devices)
			} else {
				s.ignore("deploy.resources.reservations", "the project's resources are limited, not reserved")
			}
		}
	}
	if s.in.Scale != nil && *s.in.Scale != 1 {
		s.refuse("scale", "each service is one container")
	}
	if memory != 0 && memory < minMemory {
		s.refuse("mem_limit", "a memory limit is at least 16 MiB")
	}
	s.out.MemoryMaxBytes = uint64(max(memory, 0)) //nolint:gosec // not negative
	if pids > 0 {                                 // -1 and 0 are no limit
		s.out.TasksMax = uint32(min(pids, math.MaxUint32)) //nolint:gosec // bounded
	}
}

func (s *service) namespaces() {
	switch m := s.in.NetworkMode; m {
	case "", "bridge", "default":
	case "host":
		s.refuse("network_mode", "a container cannot use the server's own network: it reaches the app's services by their names")
	default:
		s.refuse("network_mode", strconv.Quote(m)+" is not offered: an app has one network, on which all its services meet")
	}
	for key, v := range map[string]string{"pid": s.in.Pid, "uts": s.in.Uts, "cgroup": s.in.Cgroup, "userns_mode": s.in.UserNSMode, "ipc": s.in.Ipc} {
		if v != "" && v != "private" && (key != "ipc" || v != "shareable") {
			s.refuse(key, namespaces)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(s.in.Networks)) {
		if c := s.in.Networks[n]; c != nil && (c.Ipv4Address != "" || c.Ipv6Address != "" || c.MacAddress != "") {
			s.ignore("networks", "Innkeeper chooses the containers' addresses")
		}
	}
}
