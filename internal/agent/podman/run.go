// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// Runner runs podman as an account; tests replace it.
type Runner interface {
	// Podman runs podman and returns its standard output.
	Podman(ctx context.Context, a Account, args ...string) (string, error)
}

// commandTime is how long a command without a limit of its own may take:
// removing a large volume takes a while.
const commandTime = 30 * time.Minute

// Systemd runs podman in a unit of its own, with the view that services'
// units have. systemd itself starts it, so that SELinux moves it into the
// domain for containers, as it does for a service.
type Systemd struct{}

// Podman implements Runner.
func (Systemd) Podman(ctx context.Context, a Account, args ...string) (string, error) {
	return run(ctx, a, nil, args)
}

// Unshare runs a command as root of an account's containers: in the namespaces
// that they share, where the numbers of users are theirs. It sees no more of
// the server than Podman does.
func (Systemd) Unshare(ctx context.Context, a Account, input io.Reader, args ...string) error {
	_, err := run(ctx, a, input, append([]string{"unshare", "--"}, args...))
	return err
}

func run(ctx context.Context, a Account, input io.Reader, args []string) (string, error) {
	if err := clearPause("/", a); err != nil {
		return "", err
	}
	mark, err := random()
	if err != nil {
		return "", err
	}
	if _, ok := ctx.Deadline(); !ok {
		// One that never ends would hold up the account's other changes.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, commandTime)
		defer cancel()
	}
	unit := "innkeeper-podman-" + a.Name + "-" + mark + ".service"
	argv := []string{"--unit=" + unit, "--pipe", "--wait", "--quiet", "--collect", "--service-type=exec", "--description=Innkeeper: podman " + args[0] + " for " + a.Name}
	for _, l := range view(a) {
		if v, ok := strings.CutPrefix(l, "Environment="); ok {
			for e := range strings.FieldsSeq(v) {
				argv = append(argv, "--setenv="+e)
			}
			continue
		}
		argv = append(argv, "--property="+l)
	}
	argv = append(append(argv, "--", Program), args...)
	cmd := exec.CommandContext(ctx, "systemd-run", argv...) //nolint:gosec // arguments checked by the reconciler
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, &stdout, &stderr
	cmd.Cancel = func() error {
		// Ending systemd-run leaves podman running.
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return exec.CommandContext(stop, "systemctl", "stop", unit).Run() //nolint:gosec // the unit's name made above
	}
	cmd.WaitDelay = 40 * time.Second
	if err := cmd.Run(); err != nil {
		return stdout.String(), &Error{Args: args, Text: errorText(stderr.String(), err)}
	}
	return stdout.String(), nil
}

// random is a part of a name that nothing else has.
func random() (string, error) {
	b := make([]byte, 12)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

// Error is what podman said when it failed.
type Error struct {
	Args []string
	Text string
}

func (e *Error) Error() string { return "podman " + e.Args[0] + ": " + e.Text }

// sourceRE is how podman says from where it downloads, once or twice.
var sourceRE = regexp.MustCompile(`^((unable to copy from source|initializing source|copying system image from manifest list:?|parsing image configuration:?) ?(docker://\S+: )?)+`)

// errorText is the last error that podman wrote, without its prefix.
func errorText(stderr string, err error) string {
	text := ""
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "time=\"") || strings.HasPrefix(line, "Trying to pull") {
			continue
		}
		text = strings.TrimPrefix(line, "Error: ")
	}
	text = sourceRE.ReplaceAllString(text, "")
	if text == "" {
		text = err.Error()
	}
	if len(text) > 500 {
		text = strings.ToValidUTF8(text[:500], "") + "…"
	}
	return text
}

// ImageConfig is what an image says that a service's unit needs.
type ImageConfig struct {
	ID string
	// Digest is what its registry calls it; "" for one that never came from
	// one.
	Digest string
	// Created is when it was made; zero if it does not say.
	Created    time.Time
	Entrypoint []string
	// Health is its own health check; nil for none.
	Health *Health
}

// Image returns an image of the account's storage, by its name or its ID,
// and whether it is there.
func Image(ctx context.Context, r Runner, a Account, name string) (ImageConfig, bool, error) {
	ref := imageRef(name)
	text, err := r.Podman(ctx, a, "image", "inspect", ref)
	if notKnown(err) {
		return ImageConfig{}, false, nil
	}
	if err != nil {
		return ImageConfig{}, false, err
	}
	c, err := parseImage(text)
	if err != nil {
		return c, false, fmt.Errorf("podman image inspect %s: %w", ref, err)
	}
	return c, true, nil
}

// notKnown reports whether Podman does not have an image.
func notKnown(err error) bool {
	var e *Error
	return errors.As(err, &e) && (strings.Contains(e.Text, "image not known") || strings.Contains(e.Text, "no such image") || strings.Contains(e.Text, "failed to find image"))
}

// imageID is an image's ID as Podman writes it. It goes into units.
var imageID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// parseImage reads podman image inspect.
func parseImage(text string) (ImageConfig, error) {
	type healthcheck struct {
		Test        []string
		Interval    time.Duration
		Timeout     time.Duration
		StartPeriod time.Duration
		Retries     int
	}
	var images []struct {
		ID      string `json:"Id"`
		Digest  string
		Created time.Time
		Config  struct {
			Entrypoint []string
		}
		Healthcheck *healthcheck
	}
	if err := json.Unmarshal([]byte(text), &images); err != nil {
		return ImageConfig{}, err
	}
	if len(images) != 1 {
		return ImageConfig{}, fmt.Errorf("%d images", len(images))
	}
	i := images[0]
	if !imageID.MatchString(i.ID) {
		return ImageConfig{}, fmt.Errorf("the image's ID %q is not one", i.ID)
	}
	c := ImageConfig{ID: i.ID, Digest: i.Digest, Created: i.Created, Entrypoint: i.Config.Entrypoint}
	if h := i.Healthcheck; h != nil {
		c.Health = &Health{Test: h.Test, Interval: secondsOf(h.Interval), Timeout: secondsOf(h.Timeout), StartPeriod: secondsOf(h.StartPeriod), Retries: uint32(max(h.Retries, 0))} //nolint:gosec // small
	}
	return c, nil
}

func secondsOf(d time.Duration) uint32 { return uint32(max((d+time.Second-1)/time.Second, 0)) } //nolint:gosec // small

// HealthOf is the health check that a service has: the Compose file's, with
// the image's command if it gives none, or the image's own; nil for none.
// Its command is ready to run: a shell's line is given to the container's
// shell.
func HealthOf(in *agentv1.ContainerHealthCheck, image *Health) *Health {
	if in.GetDisabled() {
		return nil
	}
	h := Health{}
	if image != nil {
		h = *image
	}
	if in != nil {
		if len(in.GetTest()) > 0 {
			h.Test = in.GetTest()
			if h.Test[0] != "CMD-SHELL" {
				h.Test = append([]string{"CMD"}, h.Test...)
			}
		}
		h.Interval, h.Timeout, h.Retries, h.StartPeriod = in.GetIntervalSeconds(), in.GetTimeoutSeconds(), in.GetRetries(), in.GetStartPeriodSeconds()
	}
	if len(h.Test) < 2 || h.Test[0] == "NONE" {
		return nil
	}
	if h.Test[0] == "CMD-SHELL" {
		h.Test = append([]string{"/bin/sh", "-c"}, h.Test[1:]...)
	} else {
		h.Test = slices.Clone(h.Test[1:])
	}
	// Docker's own defaults.
	if h.Interval == 0 {
		h.Interval = 30
	}
	if h.Timeout == 0 {
		h.Timeout = 30
	}
	if h.Retries == 0 {
		h.Retries = 3
	}
	return &h
}

// Pull downloads an image into the account's storage. auth is a file with
// the project's logins that only root reads, or "".
func (h *Host) Pull(ctx context.Context, r Runner, a Account, name, auth string) error {
	args := []string{"pull", "--quiet"}
	if auth != "" {
		// Podman runs as the account, and joins the namespace of its first
		// process: it sees neither root's file nor one of its own unit's.
		b, err := os.ReadFile(auth) //nolint:gosec // root's own file
		if err != nil {
			return err
		}
		for _, d := range []struct {
			name string
			mode os.FileMode
		}{{MountsDir, 0o711}, {filepath.Join(MountsDir, a.Name), 0o710}} {
			if _, err := h.folder(d.name, d.mode, 0); err != nil {
				return err
			}
		}
		if err := chown(h.path(filepath.Join(MountsDir, a.Name)), 0, int(a.UID)); err != nil {
			return err
		}
		// An app's name has no dot, so no folder has this name; and two
		// apps may download at the same time.
		mark, err := random()
		if err != nil {
			return err
		}
		file := filepath.Join(MountsDir, a.Name, "0.logins."+mark)
		if err := writeOwned(h.path(file), b, 0o400, int(a.UID), false); err != nil {
			return err
		}
		defer func() { _ = os.Remove(h.path(file)) }()
		args = append(args, "--authfile", file)
	}
	_, err := r.Podman(ctx, a, append(args, imageRef(name))...)
	return err
}

// Limited reports whether a registry refused a download because there were
// too many: trying again soon makes it worse.
func Limited(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "toomanyrequests") || strings.Contains(s, "too many requests") || strings.Contains(s, "pull rate limit")
}

// Refused reports whether a registry asks for a login, or says that the
// image is not there, which many say of a private one too.
func Refused(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "unauthorized") || strings.Contains(s, "denied") || strings.Contains(s, "authentication required") || strings.Contains(s, "manifest unknown")
}

// authFile writes logins as podman reads them.
func authFile(logins []*agentv1.RegistryLoginSpec) []byte {
	type entry struct {
		Auth string `json:"auth"`
	}
	auths := map[string]entry{}
	for _, l := range logins {
		auths[l.GetServer()] = entry{base64.StdEncoding.EncodeToString([]byte(l.GetUsername() + ":" + l.GetPassword().GetValue()))}
	}
	b, _ := json.Marshal(map[string]any{"auths": auths}) // strings always marshal
	return b
}

// EnsureNetworks makes the account's shared network and the app's. remade
// is whether the app's was there with other addresses: its services must
// start again.
func EnsureNetworks(ctx context.Context, r Runner, a Account, app string, number uint32) (remade bool, err error) {
	for _, n := range []struct{ name, subnet string }{{holderNetwork, subnet(0)}, {NetworkName(app), subnet(number)}} {
		out, err := r.Podman(ctx, a, "network", "inspect", "--format", "{{range .Subnets}}{{.Subnet}}{{end}}", n.name)
		var e *Error
		switch {
		case err == nil && strings.TrimSpace(out) == n.subnet:
			continue
		case err == nil:
			if _, err := r.Podman(ctx, a, "network", "rm", "--force", n.name); err != nil {
				return false, err
			}
			remade = remade || n.name != holderNetwork
		case !errors.As(err, &e) || !strings.Contains(e.Text, "not found"):
			return false, err
		}
		if _, err := r.Podman(ctx, a, "network", "create", "--disable-dns", "--subnet", n.subnet, n.name); err != nil {
			return false, err
		}
	}
	return remade, nil
}

// RemoveApp removes an app's network and, if asked, its volumes, with those
// of services that its file no longer has. It reports whether the account
// has volumes left.
func RemoveApp(ctx context.Context, r Runner, a Account, app string, volumes bool) (left bool, err error) {
	if _, err := r.Podman(ctx, a, "network", "rm", "--force", NetworkName(app)); err != nil {
		return true, err
	}
	out, err := r.Podman(ctx, a, "volume", "ls", "--quiet")
	if err != nil {
		return true, err
	}
	remove := []string{"volume", "rm", "--force"}
	for name := range strings.FieldsSeq(out) {
		if volumes && strings.HasPrefix(name, VolumeName(app, "")) {
			remove = append(remove, name)
		} else {
			left = true
		}
	}
	if len(remove) > 3 {
		if _, err := r.Podman(ctx, a, remove...); err != nil {
			return true, err
		}
	}
	return left, nil
}

// RemoveImage removes an image from the account's storage, by its name or
// its ID; one that is not there is fine. Podman refuses one that a container
// uses.
func RemoveImage(ctx context.Context, r Runner, a Account, name string) error {
	_, err := r.Podman(ctx, a, "image", "rm", imageRef(name))
	if notKnown(err) {
		return nil
	}
	return err
}
