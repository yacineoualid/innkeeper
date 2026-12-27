// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// prepareLimit is how long it may take to install what a new site needs.
	prepareLimit = 20 * time.Minute
	// prepareAgain is after how long something that failed is tried again.
	prepareAgain = time.Minute
)

// preparation is whether what a new site needs is on this server.
type preparation struct {
	mu   sync.Mutex
	busy bool
	// php is the version that is there with all else.
	php string
	// problem is why it did not work, at a time.
	problem string
	at      time.Time
}

// prepare says whether what new sites need is there, and begins to install it if not
// (ADR-0051, decision 21).
func (i *installations) prepare(ctx context.Context, req *agentv1.AgentRequest, asked *agentv1.PrepareForSitesRequest) *agentv1.AgentResponse {
	php := asked.GetPhpVersion()
	if !knownPHP(php) {
		return requestError(req, agentv1.AgentError_CODE_INVALID, fmt.Sprintf("PHP version %q is not one this agent knows", php))
	}
	p := &i.prepared
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.php != php && !p.busy && i.procs.now().Sub(p.at) >= prepareAgain {
		p.busy = true
		go i.getReady(context.WithoutCancel(ctx), php)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_PrepareForSites{PrepareForSites: &agentv1.PrepareForSitesResponse{Ready: p.php == php, Problem: p.problem}}}
}

// getReady installs what is missing. What is there costs a moment.
func (i *installations) getReady(ctx context.Context, php string) {
	ctx, cancel := context.WithTimeout(ctx, prepareLimit)
	defer cancel()
	err := func() error {
		if i.sites.web == nil || i.tool == nil {
			return errors.New("this server cannot have PHP sites")
		}
		if err := i.sites.web.Ensure(ctx, []string{php}); err != nil {
			return fmt.Errorf("Apache and PHP %s: %w", php, err) //nolint:staticcheck // Apache has a capital letter
		}
		if err := i.procs.runtimes.Ensure(ctx, "php-"+php); err != nil {
			return err
		}
		if err := i.mariadb(ctx); err != nil {
			return fmt.Errorf("MariaDB: %w", err) //nolint:staticcheck // so has MariaDB
		}
		return i.tool(ctx, runtimes.WPCLI)
	}()
	p := &i.prepared
	p.mu.Lock()
	defer p.mu.Unlock()
	p.busy, p.php, p.problem, p.at = false, php, "", i.procs.now()
	if err != nil {
		p.php, p.problem = "", oneLine(err)
	}
}

// visitSite asks this server's own edge for the first page at a host.
func visitSite(ctx context.Context, address string, req *agentv1.AgentRequest, asked *agentv1.VisitSiteRequest) *agentv1.AgentResponse {
	host, err := site.CleanHost(asked.GetHost())
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, "the host: "+err.Error())
	}
	problem, err := visit.Site(ctx, address, host)
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_VisitSite{VisitSite: &agentv1.VisitSiteResponse{Problem: problem}}}
}
