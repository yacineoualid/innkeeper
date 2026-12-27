// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
)

// TestPrepareForSites: a server installs what new sites need before there is one, and says
// whether it is there.
func TestPrepareForSites(t *testing.T) {
	h := newInstallTest(t)
	web := &fakeWeb{}
	h.sites.web = web
	synctest.Test(t, func(t *testing.T) {
		ask := func(php string) *agentv1.AgentResponse {
			t.Helper()
			resp, ok := h.answer(t.Context(), &agentv1.AgentRequest{Id: "1", Body: &agentv1.AgentRequest_PrepareForSites{PrepareForSites: &agentv1.PrepareForSitesRequest{PhpVersion: php}}})
			if !ok {
				t.Fatal("it does not know the request")
			}
			synctest.Wait()
			return resp
		}
		if r := ask("5.2"); r.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("PHP 5.2: %v", r)
		}
		// The first answer comes before anything is there.
		h.mariadbErr = errors.New("no room on the disk")
		if p := ask("8.4").GetPrepareForSites(); p == nil || p.GetReady() || p.GetProblem() != "" {
			t.Errorf("at first: %v", p)
		}
		if p := ask("8.4").GetPrepareForSites(); p.GetReady() || !strings.Contains(p.GetProblem(), "MariaDB: no room on the disk") {
			t.Errorf("after it failed: %v", p)
		}
		h.mariadbErr = nil
		if ask("8.4"); h.mariadbs != 1 {
			t.Errorf("it tried %d times at once", h.mariadbs)
		}
		time.Sleep(prepareAgain)
		ask("8.4")
		if p := ask("8.4").GetPrepareForSites(); !p.GetReady() || p.GetProblem() != "" {
			t.Errorf("once it is there: %v", p)
		}
		if h.mariadbs != 2 || !slices.Contains(h.asked, runtimes.WPCLI) || !slices.Contains(h.runtimes.ensured, "php-8.4") || len(web.versions) != 2 || web.versions[1][0] != "8.4" {
			t.Errorf("MariaDB %d times, tools %v, runtimes %v, Apache with %v", h.mariadbs, h.asked, h.runtimes.ensured, web.versions)
		}
		time.Sleep(time.Hour)
		if ask("8.4"); h.mariadbs != 2 {
			t.Error("it installs again what is there")
		}
		// Another version has to come first.
		if p := ask("8.5").GetPrepareForSites(); p.GetReady() {
			t.Errorf("another version: %v", p)
		}
	})
}

func TestVisitSite(t *testing.T) {
	resp, ok := (&sites{}).answer(t.Context(), &agentv1.AgentRequest{Id: "1", Body: &agentv1.AgentRequest_VisitSite{VisitSite: &agentv1.VisitSiteRequest{Host: "not a host"}}})
	if !ok || resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("%v, %v", resp, ok)
	}
	// What a visitor would see is what it says: here, that nobody vouches for the certificate.
	edge := httptest.NewTLSServer(http.NotFoundHandler())
	defer edge.Close()
	edge.Config.ErrorLog = log.New(io.Discard, "", 0)
	req := &agentv1.AgentRequest{Id: "2"}
	resp = visitSite(t.Context(), edge.Listener.Addr().String(), req, &agentv1.VisitSiteRequest{Host: "annas.example"})
	if v := resp.GetVisitSite(); v == nil || !strings.Contains(v.GetProblem(), "certificate") {
		t.Errorf("a site without its certificate: %v", resp)
	}
	edge.Close()
	if resp = visitSite(t.Context(), edge.Listener.Addr().String(), req, &agentv1.VisitSiteRequest{Host: "annas.example"}); resp.GetError().GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("no edge: %v", resp)
	}
}
