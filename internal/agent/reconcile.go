// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

const (
	// defaultResync is how often every object is reconciled again, to
	// repair drift (ADR-0013).
	defaultResync = 10 * time.Minute
	// defaultRetry is how soon an object that failed is tried again.
	defaultRetry = time.Minute
)

// Reconciler applies the objects of one kind (ADR-0003). Both methods must
// be idempotent: running one twice changes nothing the second time.
type Reconciler interface {
	// Apply makes the node match the object's spec.
	Apply(ctx context.Context, obj *agentv1.DesiredObject) Result
	// Delete removes what Apply made. It reports OBJECT_STATE_DELETED when
	// nothing is left.
	Delete(ctx context.Context, obj *agentv1.DesiredObject) Result
}

// desiredAware is a reconciler that needs every object of its kind on the
// node, such as the site reconciler, which builds the edge's whole routing
// table.
type desiredAware interface {
	useDesired(objects func(kind string) []*agentv1.DesiredObject)
}

// backgrounder is a reconciler with work of its own while the worker runs,
// such as stopping idle PHP-FPM masters.
type backgrounder interface {
	background(ctx context.Context)
}

// requeuer is a reconciler whose background work can change what Apply
// reports, such as a process's health checks: it asks for an object to be
// reconciled again.
type requeuer interface {
	useRequeue(requeue func(kind, id string))
}

// laned is a reconciler whose objects are an account's. While one that works
// beside the others has an account's object in hand, no other object of the
// account's in a lane is reconciled, but everything else is: what an account
// can make slow, such as its containers, holds up nobody else.
type laned interface {
	// lane names the object's lane, such as its account; "" for none.
	// beside is whether its work is done beside the worker's other work.
	lane(obj *agentv1.DesiredObject) (name string, beside bool)
}

// maxLanes is how many lanes work at once.
const maxLanes = 8

// Result is what a reconciler reached.
type Result struct {
	State   agentv1.ObjectState
	Reason  string
	Message string
	// Edge is what the edge has, for an edge object; nil otherwise.
	Edge *agentv1.EdgeReport
	// Containers is how the services do, for a container app; nil otherwise.
	Containers *agentv1.ContainerAppReport
	// Firewall is how the node's firewall is, for that object; nil otherwise.
	Firewall *agentv1.FirewallReport
	// Quotas is how it is with the node's disk quotas, for that object; nil
	// otherwise.
	Quotas *agentv1.QuotasReport
	// MailDomain is how much mail there is, for a domain with mail; nil otherwise.
	MailDomain *agentv1.MailDomainReport
	// MailServer is how much the spam filter learned, for a mail server; nil
	// otherwise.
	MailServer *agentv1.MailServerReport
	// FileCheck is what the last look through an account's files found, for an account;
	// nil otherwise, and before the first.
	FileCheck *agentv1.FileCheckReport
	// VirusScanner is how it is with ClamAV, for that object; nil otherwise.
	VirusScanner *agentv1.VirusScannerReport
	// FtpServer is which FTP accounts are used, for that object; nil otherwise.
	FtpServer *agentv1.FtpServerReport
}

func ready() Result { return Result{State: agentv1.ObjectState_OBJECT_STATE_READY} }

func deleted() Result { return Result{State: agentv1.ObjectState_OBJECT_STATE_DELETED} }

func failed(reason, message string) Result {
	return Result{State: agentv1.ObjectState_OBJECT_STATE_FAILED, Reason: reason, Message: message}
}

func degraded(reason, message string) Result {
	return Result{State: agentv1.ObjectState_OBJECT_STATE_DEGRADED, Reason: reason, Message: message}
}

// worker reconciles the desired state, one object at a time but for those in
// lanes of their own, and keeps the statuses to report. It runs whether or
// not the control plane is reachable.
type worker struct {
	desired     *desired
	reconcilers map[string]Reconciler
	resync      time.Duration
	retry       time.Duration
	log         *slog.Logger

	mu sync.Mutex
	// due are the objects with something new, and again those that are only looked at once more, as all are now and then.
	due, again map[key]bool
	// turns counts what was taken, so that the second ones get a turn now and then as well.
	turns int
	// round is when the look at all of them began, and of how many; zero once it is over.
	round    time.Time
	inRound  int
	busy     map[string]bool // the lanes that work
	statuses map[key]*agentv1.ObjectStatus
	unsent   map[key]bool
	kick     chan struct{} // wakes the worker
	report   chan struct{} // tells the stream that statuses wait
	// requests answers the control plane's requests beside the worker
	// (ADR-0022).
	requests *requests
	// metrics measures the node.
	metrics *metrics
	// signIns follows attempts to sign in to it.
	signIns *signIns
	updates *updates
}

func newWorker(d *desired, reconcilers map[string]Reconciler, resync, retry time.Duration, log *slog.Logger) *worker {
	w := &worker{
		desired:     d,
		reconcilers: reconcilers,
		resync:      resync,
		retry:       retry,
		log:         log,
		due:         map[key]bool{},
		again:       map[key]bool{},
		busy:        map[string]bool{},
		statuses:    map[key]*agentv1.ObjectStatus{},
		unsent:      map[key]bool{},
		kick:        make(chan struct{}, 1),
		report:      make(chan struct{}, 1),
		requests:    newRequests(reconcilers),
		signIns:     newSignIns(),
		updates:     newUpdates(),
	}
	w.requests.answerers = append(w.requests.answerers, w.updates)
	if d != nil {
		w.requests.objects = d.ofKind
		w.metrics = newMetrics(d.ofKind)
		if q, ok := reconcilers[QuotasKind].(*quotas); ok && q.projects != nil {
			w.metrics.disk = q.projects.Uses
		}
		if a, ok := reconcilers[account.Kind].(*accounts); ok && a.outbound != nil {
			w.metrics.sentBy = a.outbound.sent
		}
		if dbs, ok := reconcilers[database.Kind].(*databases); ok && dbs.share != nil {
			w.metrics.full = dbs.share.takeFull
		}
	}
	if m, ok := reconcilers[post.ServerKind].(*mail); ok && m.senders != nil {
		w.signIns.mail = func(line string) {
			m.senders.read(line)
			if m.used != nil {
				m.used.read(line)
			}
		}
		if w.metrics != nil {
			w.metrics.waited = m.senders.takeWaited
		}
	}
	if f, ok := reconcilers[ftp.ServerKind].(*ftpServer); ok {
		f.failed = w.signIns.failedFTP
	}
	if a, ok := reconcilers[account.Kind].(*accounts); ok && a.restores != nil {
		w.requests.restored = a.restores.ended
		w.updates.atWork = a.atWork
	}
	return w
}

// connect gives the reconcilers what they ask of the worker: the node's
// objects, and a way to have one reconciled again.
func (w *worker) connect() {
	for _, r := range w.reconcilers {
		if da, ok := r.(desiredAware); ok {
			da.useDesired(w.desired.ofKind)
		}
		if rq, ok := r.(requeuer); ok {
			rq.useRequeue(func(kind, id string) { w.enqueue(key{Kind: kind, ID: id}) })
		}
	}
}

// run reconciles until ctx is cancelled: everything at start and every
// resync interval, and what changed whenever enqueue is called.
func (w *worker) run(ctx context.Context) {
	var lanes sync.WaitGroup
	defer lanes.Wait()
	w.lookAgain()
	ticker := time.NewTicker(w.resync)
	defer ticker.Stop()
	for {
		for {
			k, lane, again, ok := w.next()
			if !ok {
				break
			}
			its := ctx
			if again {
				its = context.WithValue(ctx, onlyAgain{}, true)
			}
			if lane != "" {
				lanes.Go(func() {
					w.reconcile(its, k)
					w.leave(lane)
				})
			} else {
				w.reconcile(its, k)
			}
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.kick:
		case <-ticker.C:
			w.lookAgain()
		}
	}
}

// onlyAgain marks the context of an object about which nothing is new. A reconciler that sets something up for all of its
// objects at once may believe for lookedFor that it is as it was: with hundreds of them, it would do the same hundreds of times.
type onlyAgain struct{}

const lookedFor = 30 * time.Second

func isOnlyAgain(ctx context.Context) bool { is, _ := ctx.Value(onlyAgain{}).(bool); return is }

// lookAgain has all objects looked at once more. What is new goes before them.
func (w *worker) lookAgain() {
	keys := w.desired.keys()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, k := range keys {
		w.again[k] = true
	}
	if w.round.IsZero() {
		w.round = time.Now()
	}
	w.inRound = len(w.again)
}

// enqueue marks objects to be reconciled.
func (w *worker) enqueue(keys ...key) {
	if len(keys) == 0 {
		return
	}
	w.mu.Lock()
	for _, k := range keys {
		w.due[k] = true
	}
	w.mu.Unlock()
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// everyTurn is how often one that is only looked at again goes before what is new, so that there is an end to the round
// although there is always something new.
const everyTurn = 8

// next takes a due object, in a stable order, whose lane is free: first those with something new, and then those that are
// only looked at again. It returns the lane that the object is to be reconciled in, beside the others, which
// leave frees again; "" for one that the worker does itself.
func (w *worker) next() (k key, lane string, again, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	sets := []map[key]bool{w.due, w.again}
	if w.turns%everyTurn == everyTurn-1 {
		slices.Reverse(sets)
	}
	for _, set := range sets {
		for _, k := range slices.SortedFunc(maps.Keys(set), func(a, b key) int { return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID)) }) {
			name, beside := w.laneOf(k)
			if name != "" && w.busy[name] || beside && len(w.busy) >= maxLanes {
				continue // leave wakes the worker
			}
			w.turns++
			again := !w.due[k]
			delete(w.due, k)
			delete(w.again, k)
			if len(w.again) == 0 && !w.round.IsZero() {
				w.log.Info("looked at everything again", "objects", w.inRound, "took", time.Since(w.round).Round(time.Millisecond).String())
				w.round = time.Time{}
			}
			if !beside {
				return k, "", again, true
			}
			w.busy[name] = true
			return k, name, again, true
		}
	}
	return key{}, "", false, false
}

func (w *worker) laneOf(k key) (name string, beside bool) {
	r, ok := w.reconcilers[k.Kind].(laned)
	if !ok {
		return "", false
	}
	obj := w.desired.get(k)
	if obj == nil {
		return "", false
	}
	name, beside = r.lane(obj)
	return name, beside && name != ""
}

func (w *worker) leave(lane string) {
	w.mu.Lock()
	delete(w.busy, lane)
	w.mu.Unlock()
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (w *worker) reconcile(ctx context.Context, k key) {
	obj := w.desired.get(k)
	if obj == nil {
		return
	}
	var res Result
	switch r := w.reconcilers[k.Kind]; {
	case r == nil:
		res = failed("UnknownKind", "this agent does not know objects of kind "+k.Kind+"; update it")
	case obj.GetDeleted():
		res = r.Delete(ctx, obj)
	default:
		res = r.Apply(ctx, obj)
	}
	if ctx.Err() != nil {
		return // stopped half-way: the next run starts again
	}
	log := w.log.With("object", k.String(), "generation", obj.GetGeneration())
	switch res.State {
	case agentv1.ObjectState_OBJECT_STATE_DELETED:
		if err := w.desired.forget(k, obj.GetGeneration()); err != nil {
			log.Error("cannot save the desired state", "error", err)
		}
	case agentv1.ObjectState_OBJECT_STATE_FAILED:
		log.Warn("could not apply an object; will try again", "reason", res.Reason, "message", res.Message,
			"retry_in", w.retry)
		time.AfterFunc(w.retry, func() { w.enqueue(k) })
	}
	st := &agentv1.ObjectStatus{
		Kind:       k.Kind,
		Id:         k.ID,
		Generation: obj.GetGeneration(),
		State:      res.State,
		Reason:     res.Reason,
		Message:    res.Message,
	}
	switch {
	case res.Edge != nil:
		st.Report = &agentv1.ObjectStatus_Edge{Edge: res.Edge}
	case res.Firewall != nil:
		st.Report = &agentv1.ObjectStatus_Firewall{Firewall: res.Firewall}
	case res.Quotas != nil:
		st.Report = &agentv1.ObjectStatus_Quotas{Quotas: res.Quotas}
	case res.MailDomain != nil:
		st.Report = &agentv1.ObjectStatus_MailDomain{MailDomain: res.MailDomain}
	case res.MailServer != nil:
		st.Report = &agentv1.ObjectStatus_MailServer{MailServer: res.MailServer}
	case res.FileCheck != nil:
		st.Report = &agentv1.ObjectStatus_FileCheck{FileCheck: res.FileCheck}
	case res.VirusScanner != nil:
		st.Report = &agentv1.ObjectStatus_VirusScanner{VirusScanner: res.VirusScanner}
	case res.FtpServer != nil:
		st.Report = &agentv1.ObjectStatus_FtpServer{FtpServer: res.FtpServer}
	case res.Containers != nil:
		st.Report = &agentv1.ObjectStatus_ContainerApp{ContainerApp: res.Containers}
	}
	was := w.setStatus(st, log)
	if k.Kind == account.Kind && res.State == agentv1.ObjectState_OBJECT_STATE_READY && was != res.State {
		// A new account and what it has are sent in any order. What came first failed without
		// a home, and somebody who has just ordered a site waits for it.
		w.enqueue(w.failed()...)
	}
}

// failed are the objects that could not be applied when they were last tried.
func (w *worker) failed() []key {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []key
	for k, st := range w.statuses {
		if st.GetState() == agentv1.ObjectState_OBJECT_STATE_FAILED {
			out = append(out, k)
		}
	}
	return out
}

// setStatus records a status, which is sent when it changed, and returns the state from before.
func (w *worker) setStatus(st *agentv1.ObjectStatus, log *slog.Logger) (was agentv1.ObjectState) {
	k := key{Kind: st.GetKind(), ID: st.GetId()}
	w.mu.Lock()
	old := w.statuses[k]
	same := old != nil && proto.Equal(old, st)
	if !same {
		w.statuses[k] = st
		w.unsent[k] = true
	}
	w.mu.Unlock()
	if same {
		return old.GetState()
	}
	log.Info("object reconciled", "state", st.GetState().String(), "reason", st.GetReason())
	select {
	case w.report <- struct{}{}:
	default:
	}
	return old.GetState()
}

// takeUnsent returns the statuses not sent yet. Statuses of deleted objects
// are dropped once taken: nothing more will be said about them.
func (w *worker) takeUnsent() []*agentv1.ObjectStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]*agentv1.ObjectStatus, 0, len(w.unsent))
	for k := range w.unsent {
		st := w.statuses[k]
		out = append(out, st)
		if st.GetState() == agentv1.ObjectState_OBJECT_STATE_DELETED {
			delete(w.statuses, k)
		}
	}
	clear(w.unsent)
	slices.SortFunc(out, func(a, b *agentv1.ObjectStatus) int { return compare(a.GetId(), b.GetId()) })
	return out
}

// resendAll marks every status to be sent again, for a new stream.
func (w *worker) resendAll() {
	w.mu.Lock()
	for k := range w.statuses {
		w.unsent[k] = true
	}
	n := len(w.unsent)
	w.mu.Unlock()
	if n > 0 {
		select {
		case w.report <- struct{}{}:
		default:
		}
	}
}
