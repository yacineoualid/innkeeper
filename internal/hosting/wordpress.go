// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// WordPress in PHP sites (ADR-0027, decisions 6 to 8). All of it is asked of
// the site's server (ADR-0022); nothing is kept here but the audit log.

type wordPressHandler struct{ s *Service }

// wordPressLoginPath is the page of every PHP site that takes the ticket
// (internal/agent/webstack).
const wordPressLoginPath = "/.innkeeper/login"

// phpSite returns a PHP site that is not removed.
func (h wordPressHandler) phpSite(ctx context.Context, siteID string) (db.GetSiteForSyncRow, error) {
	id, err := uuid.Parse(siteID)
	if err != nil {
		return db.GetSiteForSyncRow{}, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := h.s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && st.RemovedAt != nil) {
		return db.GetSiteForSyncRow{}, errNoSite
	}
	if err != nil {
		return db.GetSiteForSyncRow{}, h.s.fail(ctx, "read the site", err)
	}
	if st.Kind != site.KindPHP {
		return db.GetSiteForSyncRow{}, connect.NewError(connect.CodeFailedPrecondition, "only PHP sites have WordPress")
	}
	return st, nil
}

// siteHosts are the hosts that a site answers on.
type siteHosts struct {
	// domains are those that people gave it, the primary first, without the
	// ones that redirect.
	domains []string
	// preview is empty while the server's address is not known.
	preview string
}

func (h siteHosts) all() []string {
	if h.preview == "" {
		return h.domains
	}
	return append(slices.Clone(h.domains), h.preview)
}

func hostsOf(ctx context.Context, q *db.Queries, st db.GetSiteForSyncRow) (siteHosts, error) {
	var out siteHosts
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{st.ID}) // the primary first
	if err != nil {
		return out, err
	}
	ipv4, _, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return out, err
	}
	for _, d := range domains {
		if d.RedirectTo == nil {
			out.domains = append(out.domains, d.Name)
		}
	}
	out.preview = previewOf(st.Preview, st.Name, st.AccountName, ipv4)
	return out, nil
}

func (h wordPressHandler) ReadWordPress(ctx context.Context, req *hostingv1.ReadWordPressRequest) (*hostingv1.ReadWordPressResponse, error) {
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	hosts, err := hostsOf(ctx, h.s.store.Queries(), st)
	if err != nil {
		return nil, h.s.fail(ctx, "read the site's domains", err)
	}
	resp, err := h.s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadWordpress{
		ReadWordpress: &agentv1.ReadWordPressRequest{Account: st.AccountName, Site: st.Name, Refresh: req.GetRefresh()},
	}}, nodes.MaxRequestTimeout)
	if err := h.s.askError(ctx, "ask the server for the site's WordPress", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadWordpress()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no WordPress")
	}
	out := wordPressAnswer(got, hosts)
	if err := h.s.addHoles(ctx, st, got, out.GetWordpress()); err != nil {
		return nil, h.s.fail(ctx, "compare the site's WordPress with the list of known holes", err)
	}
	return out, nil
}

// wordPressAnswer is the agent's answer on a site's WordPress as the API's.
func wordPressAnswer(got *agentv1.ReadWordPressResponse, hosts siteHosts) *hostingv1.ReadWordPressResponse {
	if got.GetAbsent() || got.GetPreparing() {
		return &hostingv1.ReadWordPressResponse{Preparing: got.GetPreparing()}
	}
	w := &hostingv1.WordPress{
		Version: got.GetVersion(), NewVersion: got.GetNewVersion(), Home: got.GetHome(), Translations: got.GetTranslations(), Error: got.GetError(),
		Plugins: wordPressExtensions(got.GetPlugins()), Themes: wordPressExtensions(got.GetThemes()), MoveTo: moveTo(got.GetHome(), hosts),
	}
	if b := got.GetHeld(); b != nil {
		w.Held = &hostingv1.WordPressHeld{PaymentsInTest: b.GetPaymentsInTest(), PaymentsHeld: b.GetPaymentsHeld(), Mails: b.GetMails()}
	}
	for _, a := range got.GetAdministrators() {
		w.Administrators = append(w.Administrators, &hostingv1.WordPressAdministrator{Login: a.GetLogin(), DisplayName: a.GetDisplayName()})
	}
	return &hostingv1.ReadWordPressResponse{Wordpress: w}
}

func wordPressExtensions(in []*agentv1.WordPressExtension) []*hostingv1.WordPressExtension {
	out := make([]*hostingv1.WordPressExtension, len(in))
	for i, e := range in {
		out[i] = &hostingv1.WordPressExtension{Name: e.GetName(), Title: e.GetTitle(), Version: e.GetVersion(), NewVersion: e.GetNewVersion(), Active: e.GetActive()}
	}
	return out
}

// moveTo is where WordPress should live that says it lives at home: at the
// site's primary domain, unless it is at one of its domains, or at the
// preview of a site that has none.
func moveTo(home string, hosts siteHosts) string {
	u, err := url.Parse(home)
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	at := hosts.domains
	if len(at) == 0 {
		at = hosts.all()
	}
	if len(at) == 0 {
		return ""
	}
	if slices.Contains(at, host) {
		if u.Scheme == "https" {
			return ""
		}
		return "https://" + host // the edge has every visitor use it
	}
	return "https://" + at[0]
}

// SignInToWordPress has the site's server make a one-time ticket for one
// administrator. The panel hands it to the site in a new tab.
func (h wordPressHandler) SignInToWordPress(ctx context.Context, req *hostingv1.SignInToWordPressRequest) (*hostingv1.SignInToWordPressResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	hosts, err := hostsOf(ctx, h.s.store.Queries(), st)
	if err != nil {
		return nil, h.s.fail(ctx, "read the site's domains", err)
	}
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_SignInWordpress{
		SignInWordpress: &agentv1.SignInWordPressRequest{Account: st.AccountName, Site: st.Name, Login: req.GetLogin()},
	}}, nodes.MaxRequestTimeout)
	if err := h.s.askError(ctx, "ask the server to sign in to WordPress", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetSignInWordpress()
	host := dashboardHost(got.GetSiteUrl(), hosts)
	if host == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "WordPress lives at an address that is not one of the site's: move it to the site's address first")
	}
	out := &hostingv1.SignInToWordPressResponse{Url: "https://" + host + wordPressLoginPath, Ticket: got.GetTicket(), ExpiresAt: got.GetExpiresAt()}
	if st.LockKeySealed != nil {
		if h.s.cfg.Keyring == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "this control plane has no key-encryption key to open secrets with")
		}
		key, err := h.s.cfg.Keyring.Open(st.LockKeySealed, siteLockAAD(st.ID))
		if err != nil {
			return nil, h.s.fail(ctx, "open the site's key", err)
		}
		out.OpenUrl, out.OpenKey = "https://"+host+edgeapi.OpenPath, string(key)
	}
	if err := h.record(ctx, p, st, audit.ActionWordPressSignedIn, map[string]string{"login": req.GetLogin(), "domain": host}); err != nil {
		return nil, h.s.fail(ctx, "record the sign-in to WordPress", err)
	}
	return out, nil
}

// dashboardHost is the host that a browser must be signed in at, or "". The
// site says where its dashboard is, and may say anything: a ticket goes to
// the site's own hosts only.
func dashboardHost(siteURL string, hosts siteHosts) string {
	u, err := url.Parse(siteURL)
	if err != nil || !slices.Contains(hosts.all(), strings.ToLower(u.Host)) {
		return ""
	}
	return strings.ToLower(u.Host)
}

// record audits something that was done to a site's WordPress.
func (h wordPressHandler) record(ctx context.Context, p *auth.Principal, st db.GetSiteForSyncRow, action string, details map[string]string) error {
	ip := auth.PeerAddr(ctx)
	details["name"] = st.Name
	return h.s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: st.ID.String(), Details: details,
		})
		return err
	})
}

// start has the site's server begin a change, and audits it.
func (h wordPressHandler) start(ctx context.Context, st db.GetSiteForSyncRow, job *agentv1.StartWordPressJobRequest, action string, details map[string]string) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	job.Account, job.Site = st.AccountName, st.Name
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: job}}, 0)
	if err := h.s.askError(ctx, "ask the server to change WordPress", resp, err); err != nil {
		return err
	}
	if err := h.record(ctx, p, st, action, details); err != nil {
		return h.s.fail(ctx, "record the change to WordPress", err)
	}
	return nil
}

func (h wordPressHandler) UpdateWordPress(ctx context.Context, req *hostingv1.UpdateWordPressRequest) (*hostingv1.UpdateWordPressResponse, error) {
	if !req.GetCore() && !req.GetTranslations() && len(req.GetPlugins()) == 0 && len(req.GetThemes()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose what to update")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	// The agent checks the names.
	job := &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{
		Core: req.GetCore(), Plugins: req.GetPlugins(), Themes: req.GetThemes(), Translations: req.GetTranslations(),
	}}}
	if err := h.start(ctx, st, job, audit.ActionWordPressUpdated, updateDetails(req)); err != nil {
		return nil, err
	}
	// Somebody has seen to what stayed out when it was tried.
	if err := h.s.store.Queries().SettleWordPressTries(ctx, st.ID); err != nil {
		return nil, h.s.fail(ctx, "settle the tried updates", err)
	}
	return &hostingv1.UpdateWordPressResponse{}, nil
}

// updateDetails says in the audit log what an update is of.
func updateDetails(req *hostingv1.UpdateWordPressRequest) map[string]string {
	details := map[string]string{}
	if req.GetCore() {
		details["core"] = "yes"
	}
	if req.GetTranslations() {
		details["translations"] = "yes"
	}
	for what, names := range map[string][]string{"plugins": req.GetPlugins(), "themes": req.GetThemes()} {
		if len(names) > 20 {
			names = append(slices.Clone(names[:20]), fmt.Sprintf("and %d more", len(names)-20))
		}
		if len(names) > 0 {
			details[what] = strings.Join(names, ", ")
		}
	}
	return details
}

func (h wordPressHandler) UndoWordPressUpdate(ctx context.Context, req *hostingv1.UndoWordPressUpdateRequest) (*hostingv1.UndoWordPressUpdateResponse, error) {
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	job := &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Undo{Undo: &agentv1.WordPressUndo{}}}
	if err := h.start(ctx, st, job, audit.ActionWordPressUndone, map[string]string{}); err != nil {
		return nil, err
	}
	return &hostingv1.UndoWordPressUpdateResponse{}, nil
}

func (h wordPressHandler) MoveWordPress(ctx context.Context, req *hostingv1.MoveWordPressRequest) (*hostingv1.MoveWordPressResponse, error) {
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	hosts, err := hostsOf(ctx, h.s.store.Queries(), st)
	if err != nil {
		return nil, h.s.fail(ctx, "read the site's domains", err)
	}
	host, https := strings.CutPrefix(req.GetTo(), "https://")
	if !https || !slices.Contains(hosts.all(), host) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this is not an address of the site: read its WordPress again")
	}
	job := &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: req.GetTo()}}}
	if err := h.start(ctx, st, job, audit.ActionWordPressMoved, map[string]string{"domain": host}); err != nil {
		return nil, err
	}
	return &hostingv1.MoveWordPressResponse{}, nil
}

var (
	wordPressJobKinds = map[string]hostingv1.WordPressJobKind{
		"update": hostingv1.WordPressJobKind_WORD_PRESS_JOB_KIND_UPDATE,
		"undo":   hostingv1.WordPressJobKind_WORD_PRESS_JOB_KIND_UNDO,
		"move":   hostingv1.WordPressJobKind_WORD_PRESS_JOB_KIND_MOVE,
		"bring":  hostingv1.WordPressJobKind_WORD_PRESS_JOB_KIND_BRING,
		"off":    hostingv1.WordPressJobKind_WORD_PRESS_JOB_KIND_OFF,
	}
	wordPressJobStates = map[agentv1.WordPressJob_State]hostingv1.WordPressJobState{
		agentv1.WordPressJob_STATE_RUNNING:   hostingv1.WordPressJobState_WORD_PRESS_JOB_STATE_RUNNING,
		agentv1.WordPressJob_STATE_SUCCEEDED: hostingv1.WordPressJobState_WORD_PRESS_JOB_STATE_SUCCEEDED,
		agentv1.WordPressJob_STATE_FAILED:    hostingv1.WordPressJobState_WORD_PRESS_JOB_STATE_FAILED,
		agentv1.WordPressJob_STATE_PUT_BACK:  hostingv1.WordPressJobState_WORD_PRESS_JOB_STATE_PUT_BACK,
	}
)

// ReadWordPressJob, like a log's, is not audited.
func (h wordPressHandler) ReadWordPressJob(ctx context.Context, req *hostingv1.ReadWordPressJobRequest) (*hostingv1.ReadWordPressJobResponse, error) {
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadWordpressJob{
		ReadWordpressJob: &agentv1.ReadWordPressJobRequest{Account: st.AccountName, Site: st.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for WordPress's last change", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadWordpressJob()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no job")
	}
	out := &hostingv1.ReadWordPressJobResponse{CopyMadeAt: got.GetCopyMadeAt()}
	if j := got.GetJob(); j != nil {
		out.Job = &hostingv1.WordPressJob{
			Kind: wordPressJobKinds[j.GetKind()], State: wordPressJobStates[j.GetState()],
			StartedAt: j.GetStartedAt(), EndedAt: j.GetEndedAt(), Lines: j.GetLines(), Message: j.GetMessage(),
		}
	}
	return out, nil
}
