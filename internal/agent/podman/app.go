// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// App is what the agent keeps of a container app between two changes, in a
// file that only root reads.
type App struct {
	Network uint32 `json:"network"`
	// Hosts are the last numbers of the services' addresses: a service keeps
	// its own while others come and go, so that they need not restart.
	Hosts map[string]uint32 `json:"hosts"`
	// Images are the IDs of the images that the services run, by the names
	// in the app's file. They stay the same, whatever a name means by now,
	// until the app's images are updated.
	Images map[string]string `json:"image_ids"`
	// Unused are images that the app ran before, by name and by ID, which
	// are not removed yet: a container may still have used them.
	Unused []string `json:"unused_images,omitempty"`
}

// UseImages gives the app the images that it runs now, by name and ID, and
// remembers those that it no longer runs.
func (a *App) UseImages(ids map[string]string) {
	var names, old []string
	for name, id := range a.Images {
		if _, ok := ids[name]; !ok {
			names = append(names, name)
		}
		if ids[name] != id {
			old = append(old, id)
		}
	}
	slices.Sort(names)
	slices.Sort(old)
	// Names first: an image with several cannot be removed by its ID.
	var unused []string
	for _, i := range append(append(names, a.Unused...), old...) {
		_, name := ids[i]
		if !name && !slices.Contains(slices.Collect(maps.Values(ids)), i) && !slices.Contains(unused, i) {
			unused = append(unused, i)
		}
	}
	a.Images, a.Unused = ids, unused
}

func appFile(acct, app string) string { return filepath.Join(appDir(acct, app), "app.json") }

// LoadApp reads what is kept of an app; nothing of one that is new.
func (h *Host) LoadApp(acct, app string) (App, error) {
	var a App
	b, err := os.ReadFile(h.path(appFile(acct, app)))
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return App{}, fmt.Errorf("%s: %w", appFile(acct, app), err)
	}
	return a, nil
}

// SaveApp writes it.
func (h *Host) SaveApp(acct, app string, a App) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = h.writeSecret(appFile(acct, app), b)
	return err
}

// Update gives the app the services that it has now: new ones get an
// address, and those that are gone lose theirs. It returns the latter.
func (a *App) Update(network uint32, services []*agentv1.ContainerServiceSpec) (gone []string, err error) {
	a.Network = network
	now := map[string]uint32{}
	taken := map[uint32]bool{}
	for _, s := range services {
		if n, ok := a.Hosts[s.GetName()]; ok {
			now[s.GetName()], taken[n] = n, true
		}
	}
	next := uint32(firstHost)
	for _, s := range services {
		if _, ok := now[s.GetName()]; ok {
			continue
		}
		for taken[next] {
			next++
		}
		if next > lastHost {
			return nil, errors.New("the app has too many services")
		}
		now[s.GetName()], taken[next] = next, true
	}
	for name := range a.Hosts {
		if _, ok := now[name]; !ok {
			gone = append(gone, name)
		}
	}
	slices.Sort(gone)
	a.Hosts = now
	return gone, nil
}

// HostsFile is the /etc/hosts of the app's containers: the services find
// each other by name without a DNS server of Podman's. server is where they reach the
// server itself, for mail, by the names that Podman and Docker have for it.
func (a App) HostsFile(services []*agentv1.ContainerServiceSpec, server string) string {
	var b strings.Builder
	b.WriteString("127.0.0.1\tlocalhost\n::1\tlocalhost ip6-localhost ip6-loopback\n")
	if server != "" {
		b.WriteString(server + "\thost.containers.internal host.docker.internal\n")
	}
	for _, s := range services {
		names := []string{s.GetName()}
		for _, n := range append(slices.Clone(s.GetAliases()), s.GetHostname()) {
			if n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		fmt.Fprintf(&b, "%s\t%s\n", address(a.Network, a.Hosts[s.GetName()]), strings.Join(names, " "))
	}
	return b.String()
}

// WriteService writes a service's unit and what it starts with, and reports
// whether anything but its /etc/hosts changed: that one changes in place.
func (h *Host) WriteService(s *Service, hosts string, health *Health) (changed bool, err error) {
	spec := s.Spec
	env, secrets := splitEnvironment(spec)
	s.Secrets = s.Secrets[:0]
	base := filepath.Join(appDir(s.Account.Name, s.App), spec.GetName())
	files := map[string][]byte{base + "." + envName(-1): env, wordsPath(s.Account.Name, s.App, spec.GetName()): s.wordsFile()}
	for i, v := range secrets {
		s.Secrets = append(s.Secrets, v[0])
		files[base+"."+envName(i)] = []byte(v[1])
	}
	start := Start{
		Account: s.Account.Name, UID: s.Account.UID, App: s.App, Service: spec.GetName(),
		Hosts: hosts, Secrets: len(secrets), Health: health, SELinux: s.SELinux,
	}
	for _, m := range spec.GetMounts() {
		if m.GetKind() == "folder" {
			start.Folders = append(start.Folders, m.GetSource())
		}
	}
	for _, f := range spec.GetFiles() {
		start.Files = append(start.Files, File{Content: f.GetContent(), Mode: f.GetMode()})
	}
	for _, d := range spec.GetDependsOn() {
		start.WaitFor = append(start.WaitFor, Wait{Service: d.GetService(), Condition: d.GetCondition()})
	}
	// What an earlier environment left is a secret too.
	for i := len(secrets); ; i++ {
		if left, err := h.remove(base + "." + envName(i)); err != nil {
			return false, err
		} else if !left {
			break
		}
	}
	for name, body := range files {
		c, err := h.writeSecret(name, body)
		if err != nil {
			return false, err
		}
		changed = changed || c
	}
	c, err := h.writeStart(start)
	if err != nil {
		return false, err
	}
	unit, err := h.write(unitDir+"/"+s.Unit(), []byte(s.UnitFile()), 0o644)
	if err != nil {
		return false, err
	}
	linked, err := h.enable(s.Unit())
	return changed || c || unit || linked, err
}

// writeStart writes a Start and reports whether a running service must start
// again for it. Neither its /etc/hosts, which is replaced in place, nor its
// health check, nor what it waited for, needs that.
func (h *Host) writeStart(s Start) (bool, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return false, err
	}
	name := startFile(s.Account, s.App, s.Service)
	var old Start
	if raw, err := os.ReadFile(h.path(name)); err == nil {
		_ = json.Unmarshal(raw, &old) // else it is written anew
	}
	if _, err := h.writeSecret(name, b); err != nil {
		return false, err
	}
	old.Hosts, old.Health, old.WaitFor = s.Hosts, s.Health, s.WaitFor
	was, err := json.Marshal(old)
	return !bytes.Equal(was, b), err
}

// WriteLogins writes the app's logins for its images' registries, and
// returns the file, or "" without any.
func (h *Host) WriteLogins(acct, app string, logins []*agentv1.RegistryLoginSpec) (string, error) {
	name := filepath.Join(appDir(acct, app), "logins.json")
	if len(logins) == 0 {
		_, err := h.remove(name)
		return "", err
	}
	_, err := h.writeSecret(name, authFile(logins))
	return h.path(name), err
}

// RemoveService removes a service's files and what root mounted for it. Its
// unit must be stopped.
func (h *Host) RemoveService(acct, app, service string) error {
	if _, err := h.RemoveUnit(ServiceUnit(acct, app, service)); err != nil {
		return err
	}
	if err := Clean(h.Root, acct, app, service); err != nil {
		return err
	}
	base := filepath.Join(appDir(acct, app), service)
	for _, n := range []string{base + "." + envName(-1), wordsPath(acct, app, service), startFile(acct, app, service)} {
		if _, err := h.remove(n); err != nil {
			return err
		}
	}
	for i := 0; ; i++ {
		if left, err := h.remove(base + "." + envName(i)); err != nil || !left {
			return err
		}
	}
}

// RemoveApp removes the rest of an app's files.
func (h *Host) RemoveApp(acct, app string) error {
	if err := os.RemoveAll(h.path(appDir(acct, app))); err != nil {
		return err
	}
	_ = os.Remove(h.path(filepath.Join(AppsDir, acct))) // only if nothing else is in it
	return nil
}

// writeSecret writes a file that only root reads, in folders that only root
// enters.
func (h *Host) writeSecret(name string, body []byte) (bool, error) {
	for d := filepath.Dir(name); strings.HasPrefix(d, AppsDir); d = filepath.Dir(d) {
		if _, err := h.folder(d, 0o700, 0); err != nil {
			return false, err
		}
	}
	return h.write(name, body, 0o600)
}

// systemdUnits asks systemd.
type systemdUnits struct{}

func (systemdUnits) State(ctx context.Context, unit string) (State, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=ActiveState,Result,ExecMainExitTimestampMonotonic,ControlGroup", "--", unit).Output() //nolint:gosec // a unit's name that the agent made
	if err != nil {
		return State{}, fmt.Errorf("ask systemd: %w", err)
	}
	return parseState(string(out)), nil
}

// parseState reads systemctl show's lines.
func parseState(out string) State {
	var st State
	for line := range strings.Lines(out) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			st.Active = v
		case "Result":
			st.Result = v
		case "ExecMainExitTimestampMonotonic":
			st.Ended = v != "" && v != "0"
		case "ControlGroup":
			st.Cgroup = v
		}
	}
	return st
}
