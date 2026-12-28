// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostProposals is how many steps a model may propose for one question.
	mostProposals = 5
	// proposedFor is how long the button is there. After that, things may have changed.
	proposedFor = time.Hour
)

// step is something that a model may propose, and a person does (ADR-0056, decision 16). Each loses nothing
// and can be done again. TestSteps holds them to being few.
type step struct {
	// name is what the model calls it, and when says to the model what it is good for.
	name, when string
	// method is one of Innkeeper's own API, and field the one of its request that gets the target's ID.
	method, field string
	// target is what it is about.
	target string
	// title says what happens, for whoever clicks, and about what that means.
	title func(t db.AiTargetRow) string
	about string
}

var steps = []step{
	{
		name: "restart_app", when: "Starts a web app or a worker anew that hangs or has stopped by itself. The ID is from list_apps.", method: "innkeeper.hosting.v1.ProcessService.RestartProcess", field: "id", target: "process",
		title: func(t db.AiTargetRow) string {
			what := "web app"
			if t.What == "worker" {
				what = "worker"
			}
			return fmt.Sprintf("Start the %s %s of the project %s anew", what, t.Name, t.Project)
		},
		about: "It is away for a moment, and what it is doing now ends.",
	},
	{
		name: "restart_container_app", when: "Starts all services of a container app anew. The ID is from list_container_apps.", method: "innkeeper.hosting.v1.ContainerAppService.RestartContainerApp", field: "id", target: "container_app",
		title: func(t db.AiTargetRow) string {
			return fmt.Sprintf("Start the container app %s of the project %s anew", t.Name, t.Project)
		},
		about: "It is away for a moment. Its data stays.",
	},
	{
		name: "empty_page_cache", when: "Has the server forget the pages that it keeps of a site, if visitors see an old one. The ID is from list_sites.", method: "innkeeper.hosting.v1.SiteService.EmptySiteCache", field: "siteId", target: "site",
		title: func(t db.AiTargetRow) string {
			return fmt.Sprintf("Empty the page cache of the site %s of the project %s", t.Name, t.Project)
		},
		about: "The next visitors wait a little longer, once.",
	},
	{
		name: "back_up_now", when: "Makes a backup of a project now, such as before somebody changes a lot. The ID is from list_projects.", method: "innkeeper.backup.v1.BackupService.StartBackup", field: "accountId", target: "project",
		title: func(t db.AiTargetRow) string { return fmt.Sprintf("Back the project %s up now", t.Name) },
		about: "It takes some minutes. The backups that are there stay.",
	},
	{
		name: "lift_ban", when: "Lets an address in again that failed to sign in too often, if it is one of this person's own. The ID is from attacks.", method: "innkeeper.guard.v1.GuardService.LiftBan", field: "id", target: "ban",
		title: func(t db.AiTargetRow) string { return fmt.Sprintf("Let %s in again, which %s", t.Name, t.What) },
		about: "Do that only if you know whose address it is. Whoever goes on guessing is kept out again.",
	},
}

func (p step) descriptor() (protoreflect.MethodDescriptor, error) {
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(p.method))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p.method, err)
	}
	m, ok := d.(protoreflect.MethodDescriptor)
	if !ok || m.Input().Fields().ByJSONName(p.field) == nil {
		return nil, fmt.Errorf("%s is no method with a field %s", p.method, p.field)
	}
	return m, nil
}

// stepsFor are those that somebody has the right to do. At the support desk there is none about a server.
func stepsFor(p *auth.Principal, atDesk bool) []step {
	var out []step
	for _, x := range steps {
		if m, err := x.descriptor(); err == nil && p.Can(auth.RuleOf(m).Permission) && (!atDesk || x.target != "ban") {
			out = append(out, x)
		}
	}
	return out
}

const toolPropose = "propose"

// proposeTool is how a model proposes one of some steps.
func proposeTool(among []step) llm.Tool {
	names := make([]string, len(among))
	var about strings.Builder
	for i, x := range among {
		names[i] = x.name
		about.WriteString("\n- " + x.name + ": " + x.when)
	}
	return llm.Tool{
		Name:        toolPropose,
		Description: "Gives the person a button for one step. Nothing happens unless they click it, and you do not hear whether they do. Only after what you saw shows that it would help. The steps:" + about.String(),
		Fields: map[string]any{
			"step": map[string]any{"type": "string", "enum": names, "description": "Which one."},
			"id":   map[string]any{"type": "string", "description": "What it is about: the ID, as a tool returned it."},
		},
		Required: []string{"step", "id"},
	}
}

var errNoTarget = errors.New("there is no such thing for this step, or somebody stopped it on purpose")

// propose is the tool: it writes a step down, and gives whoever asks a button for it. mine says whether something
// may be proposed at all; at the support desk that is what belongs to the customer who asks.
func (a *answering) propose(among []step, mine func(db.AiTargetRow) bool) tool {
	var one sync.Mutex // so that several at once do not become too many
	return func(input []byte) (string, func(ctx context.Context) (string, error), error) {
		var in struct{ Step, ID string }
		_ = json.Unmarshal(input, &in)
		i := slices.IndexFunc(among, func(x step) bool { return x.name == in.Step })
		id, err := uuid.Parse(in.ID)
		if i < 0 || err != nil {
			return "", nil, errors.New("propose needs a step of the list, and the ID of what it is about")
		}
		x := among[i]
		return "", func(ctx context.Context) (string, error) {
			one.Lock()
			defer one.Unlock()
			q := a.s.store.Queries()
			t, err := a.s.targetOf(ctx, q, x, id)
			if err != nil {
				return "", err
			}
			if !mine(t) {
				return errNoTarget.Error(), nil
			}
			n, err := q.CountAiProposals(ctx, a.id)
			if err != nil {
				return "", err
			}
			if n >= mostProposals {
				return "You have proposed enough.", nil
			}
			title := x.title(t)
			got, err := q.AddAiProposal(ctx, db.AddAiProposalParams{QuestionID: a.id, UserID: a.t.user, Step: x.name, Target: id, Title: title, Now: a.s.now()})
			if store.IsNotFound(err) {
				return "They have a button for that already.", nil
			}
			if err != nil {
				return "", err
			}
			a.tell(part{proposal: &aiv1.AskProposal{Id: got.String(), Title: title, About: x.about}})
			return "They have a button now: " + title + ". You do not hear whether they click it.", nil
		}, nil
	}
}

// targetOf reads what a step would be about.
func (s *Service) targetOf(ctx context.Context, q *db.Queries, x step, id uuid.UUID) (db.AiTargetRow, error) {
	none := connect.NewError(connect.CodeNotFound, errNoTarget.Error())
	if x.target == "ban" {
		b, err := q.AiBan(ctx, db.AiBanParams{ID: id, Now: s.now()})
		if store.IsNotFound(err) {
			return db.AiTargetRow{}, none
		}
		return db.AiTargetRow{Kind: "ban", Name: network(b.Network), What: fmt.Sprintf("failed to sign in %d times until %s UTC", b.Failures, b.BeganAt.UTC().Format("2 January 15:04"))}, err
	}
	t, err := q.AiTarget(ctx, db.AiTargetParams{Kind: x.target, ID: id})
	if store.IsNotFound(err) {
		return t, none
	}
	return t, err
}

// network writes one address as such.
func network(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// DoProposed implements the AiService.
func (s *Service) DoProposed(ctx context.Context, req *aiv1.DoProposedRequest) (*aiv1.DoProposedResponse, error) {
	who, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("the proposal's ID is not valid")
	}
	q := s.store.Queries()
	p, err := q.TakeAiProposal(ctx, db.TakeAiProposalParams{ID: id, UserID: who.UserID, Now: s.now(), Since: s.now().Add(-proposedFor)})
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this was done already, or proposed more than an hour ago; ask again")
	}
	if err != nil {
		return nil, s.fail(ctx, "take a proposal", err)
	}
	if err := s.do(ctx, p); err != nil {
		if gerr := q.GiveAiProposalBack(context.WithoutCancel(ctx), id); gerr != nil {
			s.log.ErrorContext(ctx, "give a proposal back", "error", gerr)
		}
		return nil, s.fail(ctx, "do what was proposed", err)
	}
	// What was done has an entry of its own, too. This one says where it came from.
	err = s.store.Tx(context.WithoutCancel(ctx), func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionAiProposalDone, ActorUserID: &who.UserID, ActorIP: from(ctx), TargetType: "proposal", TargetID: id.String(),
			Details: map[string]string{"step": p.Title},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "write down that a proposal was done", err)
	}
	return &aiv1.DoProposedResponse{}, nil
}

// do calls the step's method in the name of whoever clicked.
func (s *Service) do(ctx context.Context, p db.TakeAiProposalRow) error {
	i := slices.IndexFunc(steps, func(x step) bool { return x.name == p.Step })
	if i < 0 {
		return connect.NewError(connect.CodeFailedPrecondition, "this step is not there any more")
	}
	x := steps[i]
	b, err := json.Marshal(map[string]string{x.field: p.Target.String()})
	if err != nil {
		return err
	}
	dot := strings.LastIndexByte(x.method, '.')
	_, err = s.cfg.Call(ctx, "", x.method[:dot]+"/"+x.method[dot+1:], b)
	return err
}
