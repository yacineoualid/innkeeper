// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

// Container apps' images (ADR-0026, decision 10). An app keeps the images
// that it has, by their IDs: neither a restart nor another app's download
// changes them. They are downloaded when they are missing, and again when
// someone asks for the newest.

// imageUpdate is how an update of an app's images goes or went.
type imageUpdate struct {
	state agentv1.ImageUpdate_State
	at    time.Time
	why   string
	// fresh is that the newest images are there and the app is to use them;
	// services are those that got another one by it.
	fresh    bool
	services []string
}

// images returns the services' images, by name. has are those that the app
// has already, by name and ID. One that is not in the account's storage is
// downloaded in the background, and the app is looked at again afterwards;
// until then a Result says so.
func (c *containerApps) images(ctx context.Context, obj *agentv1.DesiredObject, a podman.Account, spec *agentv1.ContainerAppSpec, has map[string]string) (map[string]podman.ImageConfig, *Result) {
	fail := func(reason, msg string) (map[string]podman.ImageConfig, *Result) {
		r := failed(reason, msg)
		return nil, &r
	}
	auth, err := c.host.WriteLogins(a.Name, spec.GetName(), spec.GetRegistryLogins())
	if err != nil {
		return fail("SystemError", err.Error())
	}
	c.mu.Lock()
	u := c.updates[obj.GetId()]
	fresh := u != nil && u.fresh
	c.mu.Unlock()
	images := map[string]podman.ImageConfig{}
	var missing []string
	for _, n := range imageNames(spec) {
		var refs []string
		if id := has[n]; id != "" && !fresh {
			refs = append(refs, id)
		}
		found := false
		for _, ref := range append(refs, n) {
			var i podman.ImageConfig
			if i, found, err = podman.Image(ctx, c.podman, a, ref); err != nil {
				return fail("ImageError", err.Error())
			}
			if found {
				images[n] = i
				break
			}
		}
		if !found {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return images, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pulls == nil {
		c.pulls = map[string]*pull{}
	}
	var todo, going []string
	var broken *pull
	var brokenName string
	for _, n := range missing {
		p := c.pulls[a.Name+" "+n]
		switch {
		case p != nil && p.running:
			going = append(going, shortImage(n))
		case p != nil && p.err != nil && p.generation == obj.GetGeneration() && c.now().Sub(p.at) < pullAgain(n, p.err):
			broken, brokenName = p, n
		default:
			todo, going = append(todo, n), append(going, shortImage(n))
			c.pulls[a.Name+" "+n] = &pull{running: true, generation: obj.GetGeneration()}
		}
	}
	if len(todo) > 0 {
		c.inBackground(obj.GetId(), func(ctx context.Context) { //nolint:contextcheck // it outlives this call
			for _, n := range todo {
				c.pull(ctx, a, n, auth)
			}
		})
	}
	if broken != nil {
		return fail("ImageNotDownloaded", pullProblem(brokenName, broken.err)+pullRetries(brokenName, broken.err))
	}
	r := degraded("Downloading", "it downloads "+strings.Join(going, " and ")+"; its services start once it is done")
	return nil, &r
}

// imageNames are the images that an app's file names, each once.
func imageNames(spec *agentv1.ContainerAppSpec) []string {
	var names []string
	for _, s := range spec.GetServices() {
		names = append(names, s.GetImage())
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// inBackground downloads something for an app, once an earlier download of
// the app's is done, and has the app looked at again. The caller holds the
// lock.
func (c *containerApps) inBackground(id string, work func(ctx context.Context)) {
	bg := c.bg
	if bg == nil {
		bg = context.Background()
	}
	ctx, cancel := context.WithCancel(bg)
	before := c.downloads[id]
	d := &download{cancel: cancel, done: make(chan struct{})}
	if c.downloads == nil {
		c.downloads = map[string]*download{}
	}
	c.downloads[id] = d
	go func() {
		defer close(d.done)
		defer cancel()
		if before != nil {
			<-before.done
		}
		work(ctx)
		c.mu.Lock()
		if c.downloads[id] == d {
			delete(c.downloads, id)
		}
		c.mu.Unlock()
		if c.requeue != nil && ctx.Err() == nil {
			c.requeue(container.Kind, id)
		}
	}()
}

// pull downloads one image that was missing and records how it went.
func (c *containerApps) pull(ctx context.Context, a podman.Account, name, auth string) {
	err := c.download(ctx, a, name, auth)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil || errors.Is(ctx.Err(), context.Canceled) {
		delete(c.pulls, a.Name+" "+name)
		return
	}
	p := c.pulls[a.Name+" "+name]
	p.running, p.err, p.at = false, err, c.now()
}

func (c *containerApps) download(ctx context.Context, a podman.Account, name, auth string) error {
	pctx, cancel := context.WithTimeout(ctx, pullTime)
	defer cancel()
	c.log.Info("downloading an image", "account", a.Name, "image", name)
	err := c.host.Pull(pctx, c.podman, a, name, auth)
	if err != nil && ctx.Err() == nil {
		c.log.Warn("cannot download an image", "account", a.Name, "image", name, "error", err)
	}
	return err
}

// stopDownload ends an app's downloads, before the app is removed.
func (c *containerApps) stopDownload(id string) {
	for {
		c.mu.Lock()
		d := c.downloads[id]
		c.mu.Unlock()
		if d == nil {
			return
		}
		d.cancel()
		<-d.done
	}
}

func pullAgain(name string, err error) time.Duration {
	switch {
	case !podman.Limited(err):
		return pullRetry
	case onDockerHub(name):
		return hubLimited
	}
	return pullLimited
}

func onDockerHub(name string) bool { return strings.HasPrefix(name, container.Docker+"/") }

// pullProblem says why an image could not be downloaded, and what to do, and
// pullRetries when the agent tries again.
func pullProblem(name string, err error) string {
	short := shortImage(name)
	switch {
	case podman.Limited(err) && onDockerHub(name):
		return fmt.Sprintf("Docker Hub refused %s: too many downloads from this server's address; a registry login raises the limit", short)
	case podman.Limited(err):
		return fmt.Sprintf("the registry refused %s: too many downloads from this server's address (%v)", short, err)
	case podman.Refused(err):
		return fmt.Sprintf("the registry refused %s: check its name, and set a registry login if it is private (%v)", short, err)
	}
	return fmt.Sprintf("%s could not be downloaded: %v", short, err)
}

func pullRetries(name string, err error) string {
	again := pullAgain(name, err)
	switch {
	case !podman.Limited(err) && podman.Refused(err):
		return ""
	case again == time.Hour:
		return "; the agent tries again in an hour"
	}
	return fmt.Sprintf("; the agent tries again in %d minutes", int(again.Minutes()))
}

// shortImage is an image's name as people write it.
func shortImage(name string) string {
	if n, ok := strings.CutPrefix(name, "docker.io/library/"); ok {
		return n
	}
	return strings.TrimPrefix(name, "docker.io/")
}

// useImages gives an app the images that were found for it, and notes which
// services an update gave another one.
func (c *containerApps) useImages(id string, spec *agentv1.ContainerAppSpec, app *podman.App, images map[string]podman.ImageConfig) {
	had := app.Images
	ids := make(map[string]string, len(images))
	for name, i := range images {
		ids[name] = i.ID
	}
	app.UseImages(ids)
	running := map[string]podman.ImageConfig{}
	c.mu.Lock()
	defer c.mu.Unlock()
	u := c.updates[id]
	for _, s := range spec.GetServices() {
		n := s.GetImage()
		running[s.GetName()] = images[n]
		if u != nil && u.fresh && had[n] != "" && had[n] != ids[n] {
			u.services = append(u.services, s.GetName())
		}
	}
	if c.running == nil {
		c.running, c.unused = map[string]map[string]podman.ImageConfig{}, map[string]bool{}
	}
	c.running[id], c.unused[id] = running, len(app.Unused) > 0
}

// updated ends an update of an app's images, once the app was given them.
func (c *containerApps) updated(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u := c.updates[id]; u != nil && u.fresh {
		u.state, u.at, u.fresh = agentv1.ImageUpdate_STATE_DONE, c.now(), false
	}
}

// addImages adds an app's images, and their last update, to its report.
func (c *containerApps) addImages(id string, r *agentv1.ContainerAppReport) {
	if r == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if u := c.updates[id]; u != nil {
		r.ImageUpdate = &agentv1.ImageUpdate{State: u.state, At: timestamppb.New(u.at), Message: u.why, Services: slices.Clone(u.services)}
	}
	for _, s := range r.GetServices() {
		i, ok := c.running[id][s.GetName()]
		if !ok {
			continue
		}
		s.ImageDigest = i.Digest
		if !i.Created.IsZero() {
			s.ImageCreatedAt = timestamppb.New(i.Created)
		}
	}
}

// updateImages downloads the newest image of each tag that an app names, in
// the background. Once all are there, the app is given them, which restarts
// the services that got another one. If one fails, nothing changes: services
// of an app often need each other's versions.
func (c *containerApps) updateImages(_ context.Context, r *agentv1.UpdateContainerImagesRequest) *agentv1.AgentResponse {
	spec, id, bad := c.find(r.GetAccount(), r.GetApp(), "")
	if bad == nil {
		bad = c.manageable(spec)
	}
	if bad != nil {
		return bad
	}
	// A digest always means the same image.
	names := slices.DeleteFunc(imageNames(spec), func(n string) bool { return strings.Contains(n, "@") })
	if len(names) == 0 {
		return refusal(agentv1.AgentError_CODE_INVALID, "the file names every image by its digest, which never changes: change the file for newer ones")
	}
	app, err := c.host.LoadApp(spec.GetAccount(), spec.GetName())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	if len(app.Images) == 0 {
		return refusal(agentv1.AgentError_CODE_INVALID, "nothing runs yet: the server is still putting "+spec.GetName()+" in place")
	}
	auth, err := c.host.WriteLogins(spec.GetAccount(), spec.GetName(), spec.GetRegistryLogins())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.downloads[id] != nil {
		return refusal(agentv1.AgentError_CODE_INVALID, "the server is downloading images for "+spec.GetName()+" already")
	}
	if c.updates == nil {
		c.updates = map[string]*imageUpdate{}
	}
	u := &imageUpdate{state: agentv1.ImageUpdate_STATE_RUNNING, at: c.now()}
	c.updates[id] = u
	c.inBackground(id, func(ctx context.Context) { //nolint:contextcheck // it outlives the request
		var err error
		var name string
		for _, name = range names {
			if err = c.download(ctx, podmanAccount(spec), name, auth); err != nil {
				break
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			u.state, u.at, u.why = agentv1.ImageUpdate_STATE_FAILED, c.now(), pullProblem(name, err)
			return
		}
		u.fresh = true
		delete(c.applied, id) // looked at as a whole
	})
	if c.requeue != nil {
		c.requeue(container.Kind, id)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_UpdateContainerImages{UpdateContainerImages: &agentv1.UpdateContainerImagesResponse{}}}
}

// cleanImages removes the images that an app ran before, now that its
// services run others. One that a container still uses waits for later.
func (c *containerApps) cleanImages(ctx context.Context, id string, spec *agentv1.ContainerAppSpec) {
	c.mu.Lock()
	some := c.unused[id]
	c.mu.Unlock()
	if !some {
		return
	}
	app, err := c.host.LoadApp(spec.GetAccount(), spec.GetName())
	if err != nil {
		c.log.Warn("cannot read what is kept of a container app", "account", spec.GetAccount(), "app", spec.GetName(), "error", err)
		return
	}
	app.Unused = c.removeImages(ctx, podmanAccount(spec), id, app.Unused)
	if err := c.host.SaveApp(spec.GetAccount(), spec.GetName(), app); err != nil {
		c.log.Warn("cannot write what is kept of a container app", "account", spec.GetAccount(), "app", spec.GetName(), "error", err)
	}
	c.mu.Lock()
	c.unused[id] = len(app.Unused) > 0
	c.mu.Unlock()
}

// removeImages removes images that an app no longer uses, by name and by ID,
// and returns those that stay for now. One that another app of the account
// uses is that app's.
func (c *containerApps) removeImages(ctx context.Context, a podman.Account, id string, unused []string) (left []string) {
	if len(unused) == 0 {
		return nil
	}
	used := map[string]bool{}
	for other, o := range liveContainerApps(c.objects) {
		if other == id || o.GetAccount() != a.Name {
			continue
		}
		app, err := c.host.LoadApp(a.Name, o.GetName())
		if err != nil {
			return unused
		}
		for _, n := range imageNames(o) {
			used[n] = true
			if app.Images[n] != "" {
				continue
			}
			// It is about to use the image that has the name now.
			if i, ok, err := podman.Image(ctx, c.podman, a, n); err != nil {
				return unused
			} else if ok {
				used[i.ID] = true
			}
		}
		for _, i := range app.Images {
			used[i] = true
		}
	}
	for _, i := range unused {
		if used[i] {
			continue
		}
		if err := podman.RemoveImage(ctx, c.podman, a, i); err != nil {
			c.log.Debug("an image stays for now", "account", a.Name, "image", i, "error", err)
			left = append(left, i)
		}
	}
	return left
}
