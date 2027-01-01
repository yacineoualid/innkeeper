// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// A held project's data is still to come, from a backup (ADR-0028, decision 11)
// or from another server (ADR-0060). A site that met an empty database could offer strangers its app's
// installer, and a program that finds its files missing gives up. So until the
// control plane says that all is there, its sites are closed to visitors,
// nothing of it runs, and nobody signs in as it.
//
// The same is so for a project that somebody on the staff suspended (ADR-0044).
// But its data is there: the staff may look into it, back it up, and put
// something back.

// heldLock closes the sites of held and suspended projects: no key is known to
// have this hash.
var heldLock = make([]byte, 32)

const (
	reasonHeld       = "Restoring"
	messageHeld      = "the project waits for its data"
	reasonSuspended  = "Suspended"
	messageSuspended = "the project is suspended"
)

// accountsThat are the accounts of the node of which something is so.
func accountsThat(objects func(kind string) []*agentv1.DesiredObject, so func(*agentv1.AccountSpec) bool) map[string]bool {
	if objects == nil {
		return nil
	}
	out := map[string]bool{}
	for _, o := range objects(account.Kind) {
		if a := o.GetAccount(); a != nil && !o.GetDeleted() && so(a) {
			out[a.GetName()] = true
		}
	}
	return out
}

// rests reports whether nothing of an account is to run, for either reason.
func rests(a *agentv1.AccountSpec) bool { return restsFor(a) != "" }

// restsFor is the reason, as whyResting says it; "" if the account may run.
func restsFor(a *agentv1.AccountSpec) string {
	switch {
	case a.GetHeld():
		return reasonHeld
	case a.GetSuspended():
		return reasonSuspended
	}
	return ""
}

// restingAccounts are those of the node of which nothing is to run.
func restingAccounts(objects func(kind string) []*agentv1.DesiredObject) map[string]bool {
	return accountsThat(objects, rests)
}

// heldAccounts are those whose data is still to come back.
func heldAccounts(objects func(kind string) []*agentv1.DesiredObject) map[string]bool {
	return accountsThat(objects, (*agentv1.AccountSpec).GetHeld)
}

// arrivingAccounts are those that come from another server, and are not live yet.
func arrivingAccounts(objects func(kind string) []*agentv1.DesiredObject) map[string]bool {
	return accountsThat(objects, (*agentv1.AccountSpec).GetArriving)
}

// suspendedAccounts are those that somebody suspended.
func suspendedAccounts(objects func(kind string) []*agentv1.DesiredObject) map[string]bool {
	return accountsThat(objects, (*agentv1.AccountSpec).GetSuspended)
}

// panelsOf are the panels that the customers of suspended accounts know, by the account, where that is not
// the one that the edge knows by itself.
func panelsOf(objects func(kind string) []*agentv1.DesiredObject) map[string]string {
	out := map[string]string{}
	for _, o := range objects(account.Kind) {
		if a := o.GetAccount(); a.GetPanel() != "" && !o.GetDeleted() {
			out[a.GetName()] = a.GetPanel()
		}
	}
	return out
}

// whyResting is what an account waits for, as a code; "" for one that may run.
func whyResting(objects func(kind string) []*agentv1.DesiredObject, acct string) string {
	if objects == nil {
		return ""
	}
	for _, o := range objects(account.Kind) {
		if a := o.GetAccount(); a != nil && !o.GetDeleted() && a.GetName() == acct {
			return restsFor(a)
		}
	}
	return ""
}

// whileResting says of something of an account that rests, which is set up but not used, what it waits for. why is from
// before it was set up: that takes seconds, in which the account may go on. Then all of it is looked at again (lookAgain),
// and until that has come to this one, nobody may take it for one that is used.
func whileResting(r Result, why string) Result {
	if r.State == agentv1.ObjectState_OBJECT_STATE_READY {
		r.State, r.Reason, r.Message = agentv1.ObjectState_OBJECT_STATE_DEGRADED, why, messageHeld
		if why == reasonSuspended {
			r.Message = messageSuspended
		}
	}
	return r
}

// lookAgain has everything of an account looked at again that runs, as it is to
// stop, or may go on.
func (a *accounts) lookAgain(acct string) {
	if a.objects == nil || a.requeue == nil {
		return
	}
	for kind, of := range map[string]func(o *agentv1.DesiredObject) string{
		site.Kind:         func(o *agentv1.DesiredObject) string { return o.GetSite().GetAccount() },
		process.Kind:      func(o *agentv1.DesiredObject) string { return o.GetProcess().GetAccount() },
		container.Kind:    func(o *agentv1.DesiredObject) string { return o.GetContainerApp().GetAccount() },
		installation.Kind: func(o *agentv1.DesiredObject) string { return o.GetAppInstallation().GetAccount() },
		post.DomainKind:   func(o *agentv1.DesiredObject) string { return o.GetMailDomain().GetAccount() },
	} {
		for _, o := range a.objects(kind) {
			if of(o) == acct {
				a.requeue(kind, o.GetId())
			}
		}
	}
}

// useRequeue lets an account that is no longer held have its programs run.
func (a *accounts) useRequeue(requeue func(kind, id string)) {
	a.requeue = requeue
	if a.checks != nil {
		a.checks.requeue = requeue
	}
}

// setResting notes for which reason an account rests, "" for one that does not, and reports whether that is
// new. The reason matters as well: what is set up for it says what it waits for.
func (a *accounts) setResting(acct, why string) (changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	was := a.resting[acct]
	if a.resting == nil {
		a.resting = map[string]string{}
	}
	if why != "" {
		a.resting[acct] = why
	} else {
		delete(a.resting, acct)
	}
	return was != why
}

// endAll ends everything that runs as an account, which is removed or was suspended:
// through systemd for its slice, so that its services stop instead of starting again,
// then any left outside it. Before that, its sockets are closed: a visitor who comes meanwhile
// would start its PHP, and systemd then gives up stopping the slice. The reason is a code for what
// went wrong.
func (a *accounts) endAll(ctx context.Context, name string, uid uint32) (reason string, err error) {
	if a.closePHP != nil {
		if err := a.closePHP(ctx, name); err != nil {
			return "SystemdStop", err
		}
	}
	if a.systemd.Running() {
		if err := a.systemd.Stop(ctx, sliceName(uid)); err != nil {
			return "SystemdStop", err
		}
	}
	return "ProcessesLeft", a.processes.KillUser(ctx, uid)
}

// looksInto is the account that somebody looks into with a request; "" for
// other requests.
func looksInto(req *agentv1.AgentRequest) string {
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_OpenTerminal:
		return b.OpenTerminal.GetAccount()
	case *agentv1.AgentRequest_File:
		return b.File.GetAccount()
	case *agentv1.AgentRequest_OpenDatabaseTool:
		return b.OpenDatabaseTool.GetAccount()
	case *agentv1.AgentRequest_FindDatabaseUses:
		return b.FindDatabaseUses.GetAccount()
	}
	return ""
}

// runsIn is the account that a request runs something of; "" for one that only
// reads what the agent knows, or puts backups back.
func runsIn(req *agentv1.AgentRequest) string {
	switch b := req.GetBody().(type) {
	case *agentv1.AgentRequest_RestartProcess:
		return b.RestartProcess.GetAccount()
	case *agentv1.AgentRequest_RunProcess:
		return b.RunProcess.GetAccount()
	case *agentv1.AgentRequest_BuildProcess:
		return b.BuildProcess.GetAccount()
	case *agentv1.AgentRequest_RestartContainerApp:
		return b.RestartContainerApp.GetAccount()
	case *agentv1.AgentRequest_UpdateContainerImages:
		return b.UpdateContainerImages.GetAccount()
	case *agentv1.AgentRequest_ReadWordpress:
		return b.ReadWordpress.GetAccount()
	case *agentv1.AgentRequest_SignInWordpress:
		return b.SignInWordpress.GetAccount()
	case *agentv1.AgentRequest_StartWordpressJob:
		return b.StartWordpressJob.GetAccount()
	case *agentv1.AgentRequest_StartBackup:
		return b.StartBackup.GetAccount()
	case *agentv1.AgentRequest_OpenMailbox:
		return b.OpenMailbox.GetAccount()
	case *agentv1.AgentRequest_StartUnpack:
		return b.StartUnpack.GetAccount()
	}
	return ""
}

// refuseResting answers a request that a held or suspended project cannot serve; nil
// if it can. Once its restore ended, and it is held still, something is missing: then
// people may look at what is there. Who may look into a suspended one, the control
// plane says.
func (r *requests) refuseResting(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	acct := runsIn(req)
	if acct != "" && req.GetStartBackup() == nil && suspendedAccounts(r.objects)[acct] {
		return requestError(req, agentv1.AgentError_CODE_INVALID, "the project is suspended: nothing of it runs until it goes on")
	}
	if look := looksInto(req); look != "" && (r.restored == nil || !r.restored(look)) {
		acct = look
	}
	if acct == "" || !heldAccounts(r.objects)[acct] {
		return nil
	}
	if req.GetStartBackup() != nil {
		// Nobody asks for one before the project may run: we have not heard of
		// that yet, and will in a moment.
		return requestError(req, agentv1.AgentError_CODE_BUSY, "the server has not heard yet that the project may run again")
	}
	return requestError(req, agentv1.AgentError_CODE_INVALID, "the project waits for its data: nothing can be done in it until that is there")
}
