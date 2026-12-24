// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

const (
	nginxImage    = "docker.io/library/nginx:1"
	postgresImage = "docker.io/library/postgres:16"
)

// askImages asks for the newest images of an app.
func (h *containerHarness) askImages(app string) *agentv1.AgentResponse {
	h.t.Helper()
	resp, ok := h.answer(context.Background(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_UpdateContainerImages{
		UpdateContainerImages: &agentv1.UpdateContainerImagesRequest{Account: "alpha", App: app},
	}})
	if !ok {
		h.t.Fatal("not answered")
	}
	return resp
}

// settle has everything run, and applies the app until nothing is new.
func (h *containerHarness) settle(o *agentv1.DesiredObject) Result {
	h.t.Helper()
	for _, s := range o.GetContainerApp().GetServices() {
		h.units.states["innkeeper-ctr-alpha-"+o.GetContainerApp().GetName()+"."+s.GetName()+".service"] = unitState{Active: "active", Run: "1"}
	}
	h.units.states[holderUnit] = unitState{Active: "active"}
	h.checks = nil
	r := h.apply(o)
	for len(h.again) > 0 {
		<-h.again
	}
	return r
}

func updateOf(r Result) string {
	u := r.Containers.GetImageUpdate()
	if u == nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(u.GetState().String(), "STATE_") + " " + strings.Join(u.GetServices(), ",") + " " + u.GetMessage())
}

// TestContainerImageUpdate: an app keeps its images until they are updated,
// and then the services with a newer one start again, and no other.
func TestContainerImageUpdate(t *testing.T) {
	h := newContainerHarness(t)
	o := shopApp(1)
	o.GetContainerApp().Services[0].HealthCheck = nil
	h.apply(o)
	r := h.settle(o)
	if r.State != agentv1.ObjectState_OBJECT_STATE_READY || updateOf(r) != "" {
		t.Fatalf("before: %+v", r)
	}
	web := r.Containers.GetServices()[1]
	if web.GetImageDigest() != "sha256:"+idOf(nginxImage) || !web.GetImageCreatedAt().AsTime().Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("the image that runs: %v", web)
	}
	unit := func() string {
		b, err := h.host.LoadApp("alpha", "shop")
		if err != nil {
			t.Fatal(err)
		}
		return b.Images[nginxImage]
	}

	// Another app's download gives the name to a newer image: this one runs
	// on with its own, also when it is looked at as a whole.
	newer := idOf("a newer nginx")
	h.podman.newer = map[string]string{nginxImage: newer}
	if _, err := h.podman.Podman(context.Background(), podmanAccount(o.GetContainerApp()), "pull", nginxImage); err != nil {
		t.Fatal(err)
	}
	h.units.take()
	h.clock = h.clock.Add(podmanCheck)
	if r := h.apply(o); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 || unit() != idOf(nginxImage) {
		t.Errorf("after another app's download: %+v, runs %s", r, unit())
	}

	// Updated: the app runs on while it downloads.
	release := make(chan error)
	h.podman.pulled = func(context.Context, string) error { return <-release }
	if e := h.askImages("shop").GetError(); e != nil {
		t.Fatal(e)
	}
	if r := h.news(); r.State != agentv1.ObjectState_OBJECT_STATE_READY || updateOf(r) != "RUNNING" || len(h.units.take()) != 0 {
		t.Errorf("meanwhile: %+v, %s", r, updateOf(r))
	}
	if e := h.askImages("shop").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "already") {
		t.Errorf("asked twice: %v", e)
	}
	release <- nil
	release <- nil
	h.podman.inUse = map[string]bool{idOf(nginxImage): true} // until its container is gone
	h.podman.take()
	r = h.news()
	if updateOf(r) != "DONE web" || unit() != newer {
		t.Errorf("updated: %+v, %s, runs %s", r, updateOf(r), unit())
	}
	if got := h.units.take(); !slices.Equal(got, []string{"daemon-reload", "reset-failed " + webUnit, "restart --no-block " + webUnit}) {
		t.Errorf("systemctl %q", got)
	}
	// The old image goes once its container has.
	h.podman.inUse = nil
	if r := h.settle(o); r.Containers.GetServices()[1].GetImageDigest() != "sha256:"+newer {
		t.Errorf("shown: %v", r.Containers)
	}
	if h.podman.nameless[idOf(nginxImage)] || h.unused["shop"] {
		t.Error("the old image is still there")
	}
	if !h.podman.images[nginxImage] || !h.podman.images[postgresImage] {
		t.Errorf("images that are used went: %v", h.podman.images)
	}

	// Nothing newer.
	h.podman.pulled = nil
	h.askImages("shop")
	h.news()
	if r := h.news(); updateOf(r) != "DONE" || len(h.units.take()) != 0 {
		t.Errorf("nothing newer: %s", updateOf(r))
	}

	// One that fails changes nothing, the other's newer image neither.
	h.podman.newer = map[string]string{nginxImage: idOf("newer still"), postgresImage: idOf("a newer postgres")}
	h.podman.pulled = func(_ context.Context, image string) error {
		if image == postgresImage {
			return errors.New("toomanyrequests: slow down")
		}
		return nil
	}
	h.askImages("shop")
	var last Result
	for updateOf(last) == "" || strings.HasPrefix(updateOf(last), "RUNNING") {
		last = h.news()
	}
	if !strings.HasPrefix(updateOf(last), "FAILED") || !strings.Contains(updateOf(last), "too many downloads") || strings.Contains(updateOf(last), "tries again") {
		t.Errorf("a download that fails: %s", updateOf(last))
	}
	h.clock = h.clock.Add(podmanCheck)
	if r := h.apply(o); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 || unit() != newer {
		t.Errorf("after it: %+v, runs %s", r, unit())
	}
}

func TestPullProblem(t *testing.T) {
	limited := errors.New("reading manifest: toomanyrequests: Data limit exceeded")
	for _, tc := range []struct {
		image string
		err   error
		want  string
		again time.Duration
	}{
		{
			"docker.io/library/nginx:1", limited,
			"Docker Hub refused nginx:1: too many downloads from this server's address; a registry login raises the limit; the agent tries again in an hour", time.Hour,
		},
		{
			"public.ecr.aws/docker/library/nginx:1", limited,
			"the registry refused public.ecr.aws/docker/library/nginx:1: too many downloads from this server's address (reading manifest: toomanyrequests: Data limit exceeded); the agent tries again in 10 minutes", 10 * time.Minute,
		},
		{"ghcr.io/me/app:1", errors.New("connection reset"), "ghcr.io/me/app:1 could not be downloaded: connection reset; the agent tries again in 5 minutes", 5 * time.Minute},
	} {
		if got := pullProblem(tc.image, tc.err) + pullRetries(tc.image, tc.err); got != tc.want || pullAgain(tc.image, tc.err) != tc.again {
			t.Errorf("%s: %s", tc.image, got)
		}
	}
}

// TestContainerImagesOfTwoApps: an image that another app of the account
// runs stays when one no longer needs it.
func TestContainerImagesOfTwoApps(t *testing.T) {
	h := newContainerHarness(t)
	shop, blog := shopApp(1), shopApp(1)
	shop.GetContainerApp().Services[0].HealthCheck = nil
	blog.Id, blog.GetContainerApp().Name, blog.GetContainerApp().Network = "blog", "blog", 4
	blog.GetContainerApp().Services = blog.GetContainerApp().GetServices()[1:]
	blog.GetContainerApp().Services[0].DependsOn, blog.GetContainerApp().Services[0].Ports = nil, nil
	for _, o := range []*agentv1.DesiredObject{shop, blog} {
		h.apply(o)
		h.settle(o)
	}
	// The shop gets a newer nginx: the blog runs on with the old one.
	h.podman.newer = map[string]string{nginxImage: idOf("newer")}
	h.askImages("shop")
	h.news()
	if r := h.news(); updateOf(r) != "DONE web" {
		t.Fatalf("updated: %s", updateOf(r))
	}
	h.settle(shop)
	if !h.podman.nameless[idOf(nginxImage)] {
		t.Error("the blog's image is gone")
	}
	h.units.take()
	h.clock = h.clock.Add(podmanCheck)
	if r := h.settle(blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(h.units.take()) != 0 {
		t.Errorf("the blog: %+v", r)
	}
	// Another image in the shop's file: its newer nginx goes, and the blog's
	// stays.
	next := proto.CloneOf(shop)
	next.Generation = 2
	next.GetContainerApp().Services[1].Image = "docker.io/library/caddy:2"
	h.podman.images["docker.io/library/caddy:2"] = true
	h.apply(next)
	h.settle(next)
	if h.podman.images[nginxImage] {
		t.Error("the shop's old image is still there")
	}
	if !h.podman.nameless[idOf(nginxImage)] {
		t.Error("the blog's image is gone")
	}
}

func TestContainerImageRefusals(t *testing.T) {
	h := newContainerHarness(t)
	o := shopApp(1)
	h.apps["shop"] = o
	refused := func(what, says string) {
		t.Helper()
		if e := h.askImages("shop").GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), says) {
			t.Errorf("%s: %v", what, e)
		}
	}
	refused("before it is there", "still putting shop in place")
	for _, s := range o.GetContainerApp().GetServices() {
		s.Image += "@sha256:" + idOf("x")
	}
	refused("by digest only", "names every image by its digest")
	o.GetContainerApp().Stopped = true
	refused("a stopped app", "start it first")
	if e := h.askImages("blog").GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("no such app: %v", e)
	}
	if len(h.updates) != 0 || len(h.downloads) != 0 {
		t.Errorf("something goes on: %v %v", h.updates, h.downloads)
	}
}
