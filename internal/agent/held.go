// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// A held project's data is still to come back from a backup (ADR-0028, decision
// 11). A site that met an empty database could offer strangers its app's
// installer, and a program that finds its files missing gives up. So until the
// control plane says that all is there, its sites are closed to visitors,
// nothing of it runs, and nobody signs in as it.

// heldLock closes the sites of held projects: no key is known to have this
// hash.
var heldLock = make([]byte, 32)

const (
	reasonHeld  = "Restoring"
	messageHeld = "the project waits for its data from a backup"
)

// heldAccounts are the accounts of the node that are held.
func heldAccounts(objects func(kind string) []*agentv1.DesiredObject) map[string]bool {
	if objects == nil {
		return nil
	}
	out := map[string]bool{}
	for _, o := range objects(account.Kind) {
		if a := o.GetAccount(); a.GetHeld() && !o.GetDeleted() {
			out[a.GetName()] = true
		}
	}
	return out
}

// whileHeld says of something that is set up, but not used, that it waits.
func whileHeld(r Result) Result {
	if r.State == agentv1.ObjectState_OBJECT_STATE_READY {
		r.State, r.Reason, r.Message = agentv1.ObjectState_OBJECT_STATE_DEGRADED, reasonHeld, messageHeld
	}
	return r
}

// released has all that waited for an account's data looked at again.
func (a *accounts) released(acct string) {
	if a.objects == nil || a.requeue == nil {
		return
	}
	for kind, of := range map[string]func(o *agentv1.DesiredObject) string{
		site.Kind:         func(o *agentv1.DesiredObject) string { return o.GetSite().GetAccount() },
		process.Kind:      func(o *agentv1.DesiredObject) string { return o.GetProcess().GetAccount() },
		container.Kind:    func(o *agentv1.DesiredObject) string { return o.GetContainerApp().GetAccount() },
		installation.Kind: func(o *agentv1.DesiredObject) string { return o.GetAppInstallation().GetAccount() },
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

// setHeld notes whether an account is held, and reports whether it was until
// now.
func (a *accounts) setHeld(acct string, held bool) (released bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	was := a.held[acct]
	if a.held == nil {
		a.held = map[string]bool{}
	}
	if held {
		a.held[acct] = true
	} else {
		delete(a.held, acct)
	}
	return was && !held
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
	}
	return ""
}

// refuseHeld answers a request that a held project cannot serve; nil if it can.
// Once its restore ended, and it is held still, something is missing: then
// people may look at what is there.
func (r *requests) refuseHeld(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	acct := runsIn(req)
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
	return requestError(req, agentv1.AgentError_CODE_INVALID, "the project waits for its data from a backup: nothing can be done in it until that is there")
}
