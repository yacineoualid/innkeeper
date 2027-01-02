// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Copies of WordPress sites, to try things on (ADR-0087). A copy is a site of
// its own, which its project's server fills as it installs an app. What keeps it
// from sending mail and charging people is on the server, as the site's
// desired state says that it is a copy.

// copySuffix ends the name that a copy gets if nobody chose one.
const copySuffix = "-copy"

// copyName is a name for a copy that the project does not have yet, such as
// shop-copy or shop-copy-2.
func copyName(of, suffix string, taken func(name string) bool) string {
	const longest = 32
	for n := 1; ; n++ {
		end := suffix
		if n > 1 {
			end += "-" + strconv.Itoa(n)
		}
		name := strings.TrimRight(of[:min(len(of), longest-len(end))], "-") + end
		if !taken(name) {
			return name
		}
	}
}

// CopyWordPress makes a site beside another one and has the server copy that
// one's WordPress into it: all of it, or nothing.
func (h wordPressHandler) CopyWordPress(ctx context.Context, req *hostingv1.CopyWordPressRequest) (*hostingv1.CopyWordPressResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if name := req.GetName(); name != "" {
		if err := site.CheckName(name); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
		}
	}
	of, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	var created db.Site
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, of.ID)
		if err != nil {
			return err
		}
		created, err = h.copySite(ctx, tx, q, st, newCopy{name: req.GetName(), by: p.UserID, ip: ip, now: s.cfg.Now()})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "copy a WordPress", err)
	}
	m, err := siteHandler{s}.one(ctx, of.AccountID, created.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CopyWordPressResponse{Site: m}, nil
}

// newCopy is a copy to make.
type newCopy struct {
	// name is empty for one after the site's.
	name string
	// by and ip are not set if Innkeeper makes it by itself.
	by  uuid.UUID
	ip  netip.Addr
	now time.Time
	// trying says that it is for trying updates (ADR-0088): nobody sees it, and the plan does not count it.
	trying bool
}

// copySite makes the copy's site, its database and the installation that fills
// it. The caller holds the project's lock, and that of the site that is copied.
func (h wordPressHandler) copySite(ctx context.Context, tx pgx.Tx, q *db.Queries, of db.Site, n newCopy) (db.Site, error) {
	s, id := h.s, uuid.New()
	var none db.Site
	refuse := func(why string) (db.Site, error) { return none, connect.NewError(connect.CodeFailedPrecondition, why) }
	switch {
	case of.Kind != site.KindPHP:
		return refuse("only PHP sites have WordPress")
	case of.CopyOf != nil:
		return refuse(of.Name + " is a copy itself: copy the site that it is a copy of")
	}
	if _, err := q.OpenAppInstallationOfSite(ctx, of.ID); err == nil {
		return refuse("an app is being installed into this site: wait until it is there")
	} else if !store.IsNotFound(err) {
		return none, err
	}
	a, err := q.GetHostingAccount(ctx, of.AccountID)
	if err != nil {
		return none, err
	}
	if n.name == "" {
		names, err := q.SiteNames(ctx, a.ID)
		if err != nil {
			return none, err
		}
		end := copySuffix
		if n.trying {
			end = trySuffix
		}
		// Of one that was given up, something may still be on the server.
		n.name = copyName(of.Name, end, func(name string) bool {
			if err != nil || slices.Contains(names, name) {
				return err == nil
			}
			var busy bool
			busy, err = q.AppInstallationOnServer(ctx, db.AppInstallationOnServerParams{AccountID: a.ID, SiteName: name})
			return err == nil && busy
		})
		if err != nil {
			return none, err
		}
	}
	preview, err := newPreview(ctx, q, a.CustomerID)
	if err != nil {
		return none, err
	}
	if address, err := siteAddress(ctx, q, a.Name, n.name, preview, ""); err != nil {
		return none, err
	} else if address == "" {
		return refuse("a copy needs an address, and new sites have none before their domain here: whoever runs this server enters its public address in the setup, or a domain for new sites")
	}
	if !n.trying {
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Databases: 1}); err != nil {
			return none, err
		}
	}
	by, ip := actor(n.by, n.ip)
	// The folder of one that was given up must be gone first.
	if busy, err := q.AppInstallationOnServer(ctx, db.AppInstallationOnServerParams{AccountID: a.ID, SiteName: n.name}); err != nil {
		return none, err
	} else if busy {
		return none, connect.NewError(connect.CodeAlreadyExists, "a copy named "+n.name+" is still being removed from the server: wait a moment, or choose another name")
	}
	live, err := addressNow(ctx, q, of.ID)
	if err != nil {
		return none, err
	}
	created, err := siteHandler{s}.insert(ctx, tx, q, a, newSite{
		name: n.name, kind: site.KindPHP, phpVersion: of.PhpVersion, preview: &preview, locked: true,
		copyOf: &of, copyAddress: strings.TrimPrefix(live, "https://"), trying: n.trying, by: by, ip: ip, now: n.now,
	})
	if err != nil {
		return none, err
	}
	database, user, password, err := s.appDatabase(ctx, tx, q, a, n.name, by, ip, n.now)
	if err != nil {
		return none, err
	}
	sealed, err := containerHandler{s}.seal(password, installationAAD(id))
	if err != nil {
		return none, err
	}
	if err := q.InsertAppInstallation(ctx, db.InsertAppInstallationParams{
		ID: id, AccountID: a.ID, SiteID: created.ID, DatabaseID: database, DatabaseUserID: user, CatalogApp: installation.WordPress,
		PasswordSealed: sealed, CreatedBy: by, Now: n.now,
	}); err != nil {
		return none, err
	}
	return created, s.events.Publish(ctx, tx, jobs.Event{Type: EventInstallationChanged, Subject: id.String()})
}

// removeCopy takes away what was made for a copy and goes with it: its database
// and user. Its files are the server's to remove, by the site's desired state.
// The caller holds the project's lock.
func (s *Service) removeCopy(ctx context.Context, tx pgx.Tx, q *db.Queries, siteID, by uuid.UUID, ip netip.Addr, now time.Time) error {
	i, err := q.AppInstallationOfSite(ctx, siteID)
	if store.IsNotFound(err) || (err == nil && i.FinishedAt == nil) {
		return nil // endInstallation did it
	}
	if err != nil {
		return err
	}
	return s.removeMade(ctx, tx, q, i, by, ip, now)
}

// actor is who did something, for the audit log: nobody, if Innkeeper did it by itself.
func actor(by uuid.UUID, ip netip.Addr) (*uuid.UUID, *netip.Addr) {
	if by == uuid.Nil {
		return nil, nil
	}
	return &by, &ip
}

// copyFinished runs when a server says that a copy is there. It stays closed to
// visitors, unlike a new app.
func (s *Service) copyFinished(ctx context.Context, tx pgx.Tx, q *db.Queries, st db.Site, i db.GetAppInstallationRow, events []jobs.Event, now time.Time) error {
	if err := q.SetSiteCopied(ctx, db.SetSiteCopiedParams{ID: st.ID, Now: now}); err != nil {
		return err
	}
	of := ""
	if i.CopyOfName != nil {
		of = *i.CopyOfName
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionWordPressCopied, TargetType: "site", TargetID: st.ID.String(),
		Details: map[string]string{"name": st.Name, "project": i.AccountName, "copy_of": of},
	}); err != nil {
		return err
	}
	return publishAll(ctx, s.events, tx, append(events, jobs.Event{Type: EventSiteChanged, Subject: st.ID.String()}))
}

// copyOfSite returns a site that is a copy, and its server.
func (h wordPressHandler) copyOfSite(ctx context.Context, siteID string) (db.GetSiteForSyncRow, error) {
	st, err := h.phpSite(ctx, siteID)
	if err != nil {
		return st, err
	}
	if st.CopyOf == nil {
		return st, connect.NewError(connect.CodeFailedPrecondition, st.Name+" is no copy: it sends its mail")
	}
	return st, nil
}

// heldMails asks the server for what a copy would have sent.
func (h wordPressHandler) heldMails(ctx context.Context, siteID, mailID string) ([]*hostingv1.HeldMail, error) {
	st, err := h.copyOfSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadHeldMail{
		ReadHeldMail: &agentv1.ReadHeldMailRequest{Account: st.AccountName, Site: st.Name, Id: mailID},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for the mail that a copy kept", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetReadHeldMail()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no mail")
	}
	out := make([]*hostingv1.HeldMail, 0, len(got.GetMails()))
	for _, m := range got.GetMails() {
		out = append(out, &hostingv1.HeldMail{
			Id: m.GetId(), HeldAt: m.GetHeldAt(), From: m.GetFrom(), To: m.GetTo(), Subject: m.GetSubject(), Text: m.GetText(), Attachments: m.GetAttachments(),
		})
	}
	return out, nil
}

func (h wordPressHandler) ListHeldMails(ctx context.Context, req *hostingv1.ListHeldMailsRequest) (*hostingv1.ListHeldMailsResponse, error) {
	mails, err := h.heldMails(ctx, req.GetSiteId(), "")
	if err != nil {
		return nil, err
	}
	return &hostingv1.ListHeldMailsResponse{Mails: mails}, nil
}

var errNoMail = connect.NewError(connect.CodeNotFound, "the copy no longer keeps this mail: it keeps the last 200")

func (h wordPressHandler) ReadHeldMail(ctx context.Context, req *hostingv1.ReadHeldMailRequest) (*hostingv1.ReadHeldMailResponse, error) {
	if req.GetMailId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "say which mail")
	}
	mails, err := h.heldMails(ctx, req.GetSiteId(), req.GetMailId())
	if ce, ok := errors.AsType[*connect.Error](err); ok && ce.Code() == connect.CodeNotFound && !errors.Is(err, errNoSite) {
		return nil, errNoMail
	}
	if err != nil {
		return nil, err
	}
	if len(mails) != 1 {
		return nil, errNoMail
	}
	return &hostingv1.ReadHeldMailResponse{Mail: mails[0]}, nil
}

var (
	changeKinds = map[string]hostingv1.WordPressChangeKind{
		"core":         hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_CORE,
		"plugin":       hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_PLUGIN,
		"theme":        hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_THEME,
		"translations": hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_TRANSLATIONS,
		"pictures":     hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_PICTURES,
		"files":        hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_FILES,
		"look":         hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_LOOK,
		"post":         hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_POST,
		"terms":        hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_TERMS,
		"settings":     hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_SETTINGS,
		"table":        hostingv1.WordPressChangeKind_WORD_PRESS_CHANGE_KIND_TABLE,
	}
	changeStates = map[string]hostingv1.WordPressChangeState{
		"added":   hostingv1.WordPressChangeState_WORD_PRESS_CHANGE_STATE_ADDED,
		"changed": hostingv1.WordPressChangeState_WORD_PRESS_CHANGE_STATE_CHANGED,
		"removed": hostingv1.WordPressChangeState_WORD_PRESS_CHANGE_STATE_REMOVED,
	}
)

// CompareWordPressCopy, like reading a WordPress, is not audited.
func (h wordPressHandler) CompareWordPressCopy(ctx context.Context, req *hostingv1.CompareWordPressCopyRequest) (*hostingv1.CompareWordPressCopyResponse, error) {
	st, _, err := h.copyAndLive(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CompareWordpressCopy{
		CompareWordpressCopy: &agentv1.CompareWordPressCopyRequest{Account: st.AccountName, Site: st.Name},
	}}, nodes.MaxRequestTimeout)
	if err := h.s.askError(ctx, "ask the server to compare a copy with its site", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetCompareWordpressCopy()
	switch {
	case got == nil:
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no comparison")
	case got.GetError() != "":
		return nil, connect.NewError(connect.CodeFailedPrecondition, got.GetError())
	}
	s := got.GetSince()
	out := &hostingv1.CompareWordPressCopyResponse{
		More: got.GetMore(), Skipped: got.GetSkipped(),
		Since: &hostingv1.WordPressSince{Orders: s.GetOrders(), Comments: s.GetComments(), People: s.GetPeople(), Posts: s.GetPosts()},
	}
	for _, c := range got.GetChanges() {
		out.Changes = append(out.Changes, &hostingv1.WordPressChange{
			Id: c.GetId(), Kind: changeKinds[c.GetKind()], Title: c.GetTitle(), Type: c.GetType(), State: changeStates[c.GetState()],
			FromVersion: c.GetFrom(), ToVersion: c.GetTo(), Count: c.GetCount(), LiveChanged: c.GetLiveChanged(),
			TurnedOn: c.GetActive() == "on", TurnedOff: c.GetActive() == "off", Names: c.GetNames(),
		})
	}
	return out, nil
}

// copyAndLive returns a copy that is there, and the site that it was made of.
func (h wordPressHandler) copyAndLive(ctx context.Context, siteID string) (here, live db.GetSiteForSyncRow, err error) {
	if here, err = h.copyOfSite(ctx, siteID); err != nil {
		return here, live, err
	}
	if here.CopiedAt == nil {
		return here, live, connect.NewError(connect.CodeFailedPrecondition, "the copy is still being made")
	}
	live, err = h.s.store.Queries().GetSiteForSync(ctx, *here.CopyOf)
	if err != nil {
		return here, live, h.s.fail(ctx, "read the site of a copy", err)
	}
	if live.RemovedAt != nil || live.Kind != site.KindPHP {
		return here, live, connect.NewError(connect.CodeFailedPrecondition, "the site "+live.Name+", which this is a copy of, is gone, or is no PHP site any longer")
	}
	return here, live, nil
}

// BringWordPressCopy begins a change of the live site, which its job tells of.
func (h wordPressHandler) BringWordPressCopy(ctx context.Context, req *hostingv1.BringWordPressCopyRequest) (*hostingv1.BringWordPressCopyResponse, error) {
	if len(req.GetChangeIds()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose what to bring")
	}
	here, live, err := h.copyAndLive(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	// The agent checks the names.
	job := &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Bring{Bring: &agentv1.WordPressBring{
		Copy: here.Name, Changes: req.GetChangeIds(), Over: req.GetOverwriteIds(),
	}}}
	details := map[string]string{"copy": here.Name, "changes": strconv.Itoa(len(req.GetChangeIds()))}
	if n := len(req.GetOverwriteIds()); n > 0 {
		details["overwritten"] = strconv.Itoa(n)
	}
	if err := h.start(ctx, live, job, audit.ActionWordPressBrought, details); err != nil {
		return nil, err
	}
	return &hostingv1.BringWordPressCopyResponse{}, nil
}
