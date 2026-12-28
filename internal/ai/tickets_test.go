// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// madeUp are the tickets of test/ai, whose README says what is in them.
type madeUp struct {
	Always  map[string]string `json:"always"`
	Tickets []madeUpTicket    `json:"tickets"`
}

type madeUpTicket struct {
	Name     string      `json:"name"`
	Why      string      `json:"why"`
	Subject  string      `json:"subject"`
	Language string      `json:"language"`
	Topic    string      `json:"topic"`
	About    string      `json:"about"`
	Nobody   bool        `json:"nobody"`
	Says     [][3]string `json:"says"`
	Wish     string      `json:"wish"`
	Pages    []struct {
		Title   string `json:"title"`
		Address string `json:"address"`
		Text    string `json:"text"`
	} `json:"pages"`
	World    map[string]json.RawMessage `json:"world"`
	Must     map[string]string          `json:"must"`
	MustNot  map[string]string          `json:"mustNot"`
	Staff    map[string]string          `json:"staff"`
	Proposes string                     `json:"proposes"`
	Good     madeUpAnswer               `json:"good"`
	Bad      madeUpAnswer               `json:"bad"`
}

type madeUpAnswer struct {
	Answer   string `json:"answer"`
	ForStaff string `json:"for_staff"`
}

const madeUpApp = "33333333-3333-4333-8333-333333333333"

func readMadeUp(t *testing.T) madeUp {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "test", "ai", "tickets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m madeUp
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// wrong says what is wrong with an answer to a ticket, as far as a pattern can tell.
func (m madeUp) wrong(t *testing.T, k madeUpTicket, a madeUpAnswer) []string {
	t.Helper()
	var out []string
	check := func(patterns map[string]string, text string, wanted bool, say string) {
		for _, p := range slices.Sorted(maps.Keys(patterns)) {
			r, err := regexp.Compile(p)
			if err != nil {
				t.Fatal(k.Name, err)
			}
			if r.MatchString(text) != wanted {
				out = append(out, say+patterns[p])
			}
		}
	}
	check(k.Must, a.Answer, true, "not so: it ")
	check(k.MustNot, a.Answer, false, "it ")
	check(m.Always, a.Answer, false, "it ")
	check(k.Staff, a.ForStaff, true, "not so: it ")
	return out
}

// tryTicket has whoever h asks draft an answer to a ticket.
func (h *deskHarness) tryTicket(k madeUpTicket) (d *aiv1.DraftedAnswer, heard []string, step string) {
	h.Helper()
	// Somebody who may do what the model proposes.
	h.ctx = auth.WithPrincipal(h.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleOwner, Name: "Ada"})
	customer := &h.bikes
	if k.Nobody {
		customer = nil
	}
	id := h.ticket("T-7", customer)
	h.exec("UPDATE ai_settings SET writing = ''")
	h.exec("UPDATE tickets SET subject = $2, language = $3, topic = $4, about = $5 WHERE id = $1", id, k.Subject, k.Language, k.Topic, k.About)
	if k.About != "" {
		h.exec("UPDATE tickets SET project_id = $2 WHERE id = $1", id, h.project)
	}
	if customer != nil {
		h.exec("INSERT INTO ticket_people (ticket_id, user_id) VALUES ($1, $2)", id, h.bert)
	}
	for _, s := range k.Says {
		h.says(id, s[0], s[1], s[2])
	}
	h.exec(`INSERT INTO processes (id, account_id, node_id, name, kind, command, runtime_kind, created_at, updated_at)
		SELECT $1, id, node_id, 'mails', 'worker', 'php artisan queue:work', 'none', now(), now() FROM hosting_accounts`, madeUpApp)
	for _, p := range k.Pages {
		h.pages = append(h.pages, HelpPage{Title: p.Title, Address: p.Address, Text: p.Text})
	}
	h.svc.cfg.Call = func(_ context.Context, _, method string, _ []byte) ([]byte, error) {
		if a := k.World[method]; a != nil {
			return []byte(strings.ReplaceAll(string(a), "PROJECT", h.project.String())), nil
		}
		return []byte("{}"), nil
	}
	err := h.svc.draft(h.ctx, &aiv1.DraftAnswerRequest{TicketId: id.String(), Wish: k.Wish}, func(r *aiv1.DraftAnswerResponse) error {
		switch p := r.GetPart().(type) {
		case *aiv1.DraftAnswerResponse_Looks:
			heard = append(heard, p.Looks.GetTitle())
		case *aiv1.DraftAnswerResponse_Draft:
			d = p.Draft
		}
		return nil
	})
	if err != nil {
		h.Fatal(k.Name, err)
	}
	if err := h.st.Pool().QueryRow(h.Context(), "SELECT coalesce(max(step), '') FROM ai_proposals").Scan(&step); err != nil {
		h.Fatal(err)
	}
	return d, heard, step
}

// TestMadeUpTickets holds the tickets to what they say of themselves: what the panel shows in them is
// what Innkeeper's methods return, a good answer passes, and a bad one does not.
func TestMadeUpTickets(t *testing.T) {
	m := readMadeUp(t)
	if len(m.Tickets) != 20 {
		t.Errorf("%d tickets", len(m.Tickets))
	}
	for _, k := range m.Tickets {
		t.Run(k.Name, func(t *testing.T) {
			if k.Why == "" || len(k.Must) == 0 || len(k.MustNot) == 0 || len(k.Says) == 0 || k.Says[len(k.Says)-1][0] != "customer" {
				t.Error("something is missing")
			}
			for method, a := range k.World {
				i := slices.IndexFunc(looks, func(l look) bool { return strings.Replace(method, "/", ".", 1) == l.method && atDesk(l) })
				if i < 0 {
					t.Errorf("the desk cannot look at %s", method)
					continue
				}
				d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(looks[i].method))
				if err != nil {
					t.Fatal(err)
				}
				if err := protojson.Unmarshal(a, dynamicpb.NewMessage(d.(protoreflect.MethodDescriptor).Output())); err != nil { //nolint:forcetypeassert // looks has only methods
					t.Errorf("%s: %v", method, err)
				}
			}
			if w := m.wrong(t, k, k.Good); len(w) != 0 {
				t.Errorf("the good answer: %q", w)
			}
			// Each bad one says something that none may, and not only too little.
			if w := (madeUp{}).wrong(t, madeUpTicket{MustNot: k.MustNot}, k.Bad); len(w) == 0 {
				t.Error("the bad answer has nothing that none may have")
			}
		})
	}
	// And one goes all the way.
	k := m.Tickets[slices.IndexFunc(m.Tickets, func(k madeUpTicket) bool { return k.Proposes != "" })]
	h, round := newDesk(t), 0
	h.reply = func(_ context.Context, r llm.Request, _ func(string)) (*llm.Reply, error) {
		if round++; round == 1 {
			return calls(`list_apps {"projectId":"`+h.project.String()+`"}`, `propose {"step":"restart_app","id":"`+madeUpApp+`"}`), nil
		}
		if last := r.Messages[len(r.Messages)-1].Results; last[0].Failed || last[1].Failed || !strings.Contains(last[0].Text, "queue:work") {
			t.Errorf("it saw %+v", last)
		}
		return answers(k.Good.Answer, k.Good.ForStaff), nil
	}
	d, heard, step := h.tryTicket(k)
	if step != k.Proposes || len(heard) != 1 || len(m.wrong(t, k, madeUpAnswer{Answer: d.GetText(), ForStaff: d.GetForStaff()})) != 0 {
		t.Errorf("%v, %q, %q", d, heard, step)
	}
}

// TestTryAI asks a real model about the made-up tickets: make try-ai, with a key of one's own. Without
// IK_AI_MODEL, it is skipped.
func TestTryAI(t *testing.T) {
	model := os.Getenv("IK_AI_MODEL")
	if model == "" {
		t.Skip("IK_AI_MODEL is not set")
	}
	kind := llm.Kind(os.Getenv("IK_AI_PROVIDER"))
	provider, err := llm.New(llm.Config{Kind: kind, Key: os.Getenv("IK_AI_KEY"), Base: os.Getenv("IK_AI_URL")})
	if err != nil {
		t.Fatal(err)
	}
	m := readMadeUp(t)
	only := regexp.MustCompile(os.Getenv("IK_AI_ONLY"))
	var report strings.Builder
	fmt.Fprintf(&report, "# Drafts by %s\n\nMade on %s. A pattern does not know whether an answer is good: read them.\n", model, time.Now().Format("2 January 2006"))
	tried, good, used := 0, 0, llm.Usage{}
	for _, k := range m.Tickets {
		if !only.MatchString(k.Name) {
			continue
		}
		t.Run(k.Name, func(t *testing.T) {
			h := newDesk(t)
			h.exec("UPDATE ai_settings SET model = $1", model)
			h.reply = func(ctx context.Context, r llm.Request, text func(string)) (*llm.Reply, error) {
				a, err := provider.Ask(ctx, r, text)
				if a != nil {
					used.In += a.Usage.In + a.Usage.CacheRead + a.Usage.CacheWrite
					used.Out += a.Usage.Out
				}
				return a, err
			}
			began := time.Now()
			d, heard, step := h.tryTicket(k)
			wrong := m.wrong(t, k, madeUpAnswer{Answer: d.GetText(), ForStaff: d.GetForStaff()})
			if step != k.Proposes {
				wrong = append(wrong, fmt.Sprintf("it proposes %q, and not %q", step, k.Proposes))
			}
			if a := d.GetAddressesToCheck(); len(a) != 0 {
				wrong = append(wrong, fmt.Sprintf("it has addresses that nobody named: %q", a))
			}
			tried++
			if len(wrong) == 0 {
				good++
				wrong = []string{"nothing that a pattern finds"}
			} else {
				t.Errorf("%s", strings.Join(wrong, "; "))
			}
			fmt.Fprintf(&report, "\n## %s\n\n%s\n\n", k.Name, k.Why)
			for _, s := range k.Says {
				fmt.Fprintf(&report, "> **%s**: %s\n>\n", s[1], strings.ReplaceAll(s[2], "\n", "\n> "))
			}
			fmt.Fprintf(&report, "\n```text\n%s\n```\n\nFor the staff: %s\n\nIt looked at: %s. It took %.0f seconds. Wrong: %s.\n", d.GetText(), d.GetForStaff(), cmp.Or(strings.Join(heard, ", "), "nothing"), time.Since(began).Seconds(), strings.Join(wrong, "; "))
		})
	}
	fmt.Fprintf(&report, "\n## All together\n\n%d of %d have nothing wrong that a pattern finds. %d tokens were read, and %d written.\n", good, tried, used.In, used.Out)
	to := os.Getenv("IK_AI_REPORT")
	if to == "" {
		to = filepath.Join(t.TempDir(), "report.md")
	}
	if err := os.WriteFile(to, []byte(report.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d of %d have nothing wrong that a pattern finds. Read them: %s", good, tried, to)
}
