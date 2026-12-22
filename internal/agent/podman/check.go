// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"
	"unicode"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
)

var (
	serviceRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$`)
	hostnameRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,61}[A-Za-z0-9])?$`)
	imageRE    = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._:/@-]{0,511}$`)
	nameRE     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	userRE     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,63})?$`)
	variableRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
	wordRE     = regexp.MustCompile(`^[A-Z0-9_+-]{1,32}$`)
)

// CheckApp checks an app again before anything of it is in a path, a unit
// or a command: the control plane checked the Compose file (package
// compose). removed is whether the app is taken off the server; its secrets
// are sealed then, and only its names are used.
func CheckApp(spec *agentv1.ContainerAppSpec, removed bool) error {
	switch {
	case spec == nil:
		return errors.New("the object has no container app spec")
	case account.CheckName(spec.GetAccount()) != nil:
		return fmt.Errorf("account name %q is not valid", spec.GetAccount())
	case account.CheckUID(spec.GetUid()) != nil:
		return fmt.Errorf("UID %d is outside the range for accounts", spec.GetUid())
	case process.CheckName(spec.GetName()) != nil:
		return fmt.Errorf("app name %q is not valid", spec.GetName())
	case spec.GetIdBase() < container.IDBase(0) || spec.GetIdCount() != container.IDCount ||
		uint64(spec.GetIdBase())+uint64(spec.GetIdCount()) > math.MaxInt32+1:
		return fmt.Errorf("the range of IDs from %d is not one for accounts", spec.GetIdBase())
	case spec.GetNetwork() < 1 || spec.GetNetwork() > container.LastNetwork:
		return fmt.Errorf("network %d is outside the range for apps", spec.GetNetwork())
	case len(spec.GetServices()) == 0 || len(spec.GetServices()) > container.MaxServices:
		return fmt.Errorf("the app has %d services", len(spec.GetServices()))
	}
	names := map[string]bool{}
	for _, s := range spec.GetServices() {
		if !serviceRE.MatchString(s.GetName()) || names[s.GetName()] {
			return fmt.Errorf("service name %q is not valid", s.GetName())
		}
		names[s.GetName()] = true
	}
	for _, s := range spec.GetServices() {
		if err := checkService(s, names, removed); err != nil {
			return fmt.Errorf("service %s: %w", s.GetName(), err)
		}
	}
	return nil
}

func checkService(s *agentv1.ContainerServiceSpec, names map[string]bool, removed bool) error {
	switch {
	case !imageRE.MatchString(s.GetImage()):
		return fmt.Errorf("image %q is not valid", s.GetImage())
	case s.GetRestart() != "always" && s.GetRestart() != "on-failure" && s.GetRestart() != "no":
		return fmt.Errorf("restart policy %q is not known; update the agent", s.GetRestart())
	case s.GetUser() != "" && !userRE.MatchString(s.GetUser()):
		return fmt.Errorf("user %q is not valid", s.GetUser())
	case s.GetHostname() != "" && !hostnameRE.MatchString(s.GetHostname()):
		return fmt.Errorf("host name %q is not valid", s.GetHostname())
	case s.GetWorkingDir() != "" && s.GetWorkingDir() != "/" && !validTarget(s.GetWorkingDir()):
		return fmt.Errorf("working folder %q is not valid", s.GetWorkingDir())
	case s.GetStopSignal() != "" && !wordRE.MatchString(s.GetStopSignal()):
		return fmt.Errorf("signal %q is not valid", s.GetStopSignal())
	case s.GetStopGraceSeconds() > 3600:
		return errors.New("the time to stop is over an hour")
	}
	for _, a := range s.GetAliases() {
		if !serviceRE.MatchString(a) {
			return fmt.Errorf("alias %q is not valid", a)
		}
	}
	for _, c := range s.GetCapDrop() {
		if !wordRE.MatchString(c) {
			return fmt.Errorf("capability %q is not valid", c)
		}
	}
	for _, d := range s.GetDependsOn() {
		if !names[d.GetService()] || d.GetService() == s.GetName() {
			return fmt.Errorf("it depends on %q, which is not another service", d.GetService())
		}
		if c := d.GetCondition(); c != "started" && c != "healthy" && c != "completed" {
			return fmt.Errorf("the condition %q is not known; update the agent", c)
		}
	}
	for _, p := range s.GetPorts() {
		if p.GetPort() < process.FirstPort || p.GetPort() > process.LastPort || p.GetContainerPort() < 1 || p.GetContainerPort() > math.MaxUint16 {
			return fmt.Errorf("port %d:%d is outside the range", p.GetPort(), p.GetContainerPort())
		}
	}
	for _, m := range s.GetMounts() {
		src := m.GetSource()
		ok := validTarget(m.GetTarget())
		switch m.GetKind() {
		case "volume":
			ok = ok && nameRE.MatchString(src)
		case "folder":
			ok = ok && (src == "" || (path.Clean("/"+src) == "/"+src && !strings.ContainsFunc(src, unicode.IsControl)))
		case "tmpfs":
			ok = ok && src == ""
		default:
			return fmt.Errorf("mounts of kind %q are not known; update the agent", m.GetKind())
		}
		if !ok {
			return fmt.Errorf("the mount of %q at %q is not valid", src, m.GetTarget())
		}
	}
	for _, f := range s.GetFiles() {
		if !validTarget(f.GetTarget()) {
			return fmt.Errorf("the file at %q is not valid", f.GetTarget())
		}
	}
	for _, words := range [][]string{s.GetCommand().GetValues(), s.GetEntrypoint().GetValues(), s.GetHealthCheck().GetTest()} {
		for _, w := range words {
			if strings.ContainsRune(w, 0) {
				return errors.New("a command has a NUL character")
			}
		}
	}
	if removed {
		return nil
	}
	for _, v := range s.GetEnvironment() {
		if !variableRE.MatchString(v.GetName()) {
			return fmt.Errorf("variable %q is not valid", v.GetName())
		}
		for _, p := range v.GetParts() {
			if len(p.GetSealed()) > 0 {
				return fmt.Errorf("the secret in %s came sealed: the control plane must open it as it sends it", v.GetName())
			}
			if strings.ContainsRune(p.GetValue(), 0) {
				return fmt.Errorf("variable %s has a NUL character", v.GetName())
			}
		}
	}
	return nil
}

// validTarget reports whether a path in a container can be an argument of
// podman's.
func validTarget(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && p != "/" && len(p) <= 1024 && !strings.ContainsAny(p, ":,") && !strings.ContainsFunc(p, unicode.IsControl)
}
