// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/statuspage"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxWords      = 5000
	maxServerName = 40
	// longest is how long work can be planned to take.
	longest = 14 * 24 * time.Hour
)

var statusParts = map[statuspage.Part]answersv1.StatusPart{
	statuspage.Sites: answersv1.StatusPart_STATUS_PART_SITES, statuspage.Email: answersv1.StatusPart_STATUS_PART_EMAIL, statuspage.Databases: answersv1.StatusPart_STATUS_PART_DATABASES,
	statuspage.Panel: answersv1.StatusPart_STATUS_PART_PANEL, statuspage.DNS: answersv1.StatusPart_STATUS_PART_NAME_SERVERS,
}

func partMessages(parts []statuspage.Part) []answersv1.StatusPart {
	out := make([]answersv1.StatusPart, len(parts))
	for i, p := range parts {
		out[i] = statusParts[p]
	}
	return out
}

// message is an entry as the contract has it.
func (k knownStatus) message(e db.StatusEntry) *answersv1.StatusEntry {
	out := &answersv1.StatusEntry{Id: e.ID.String(), Work: e.Work, State: answersv1.StatusState_STATUS_STATE_TROUBLE, BeganAt: timestamppb.New(e.BeganAt), EndsAt: stamp(e.EndsAt)}
	if e.State == "away" {
		out.State = answersv1.StatusState_STATUS_STATE_AWAY
	}
	for _, p := range e.Parts {
		out.Parts = append(out.Parts, statusParts[statuspage.Part(p)])
	}
	if e.NodeID != nil {
		out.ServerId = e.NodeID.String()
		for _, s := range k.servers {
			if s.ID == *e.NodeID {
				out.Server = s.shownAs
			}
		}
	}
	for _, w := range k.words[e.ID] {
		m := &answersv1.StatusWords{At: timestamppb.New(w.At)}
		for _, language := range []string{"en", "de"} {
			if t := w.Text[language]; t != "" {
				m.Texts = append(m.Texts, &answersv1.StatusText{Language: language, Text: t})
			}
		}
		out.Words = append(out.Words, m)
	}
	return out
}

// ReadStatus implements the StatusService.
func (s *Service) ReadStatus(ctx context.Context, _ *answersv1.ReadStatusRequest) (*answersv1.ReadStatusResponse, error) {
	q, now, out := s.store.Queries(), s.cfg.Now(), &answersv1.ReadStatusResponse{}
	k, err := readStatus(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read how the servers are", err)
	}
	if !k.settings.Shown {
		return out, nil
	}
	var theirs []uuid.UUID
	if p, ok := auth.PrincipalFrom(ctx); ok {
		if theirs, err = q.ServersOfPerson(ctx, p.UserID); err != nil {
			return nil, s.fail(ctx, "see which servers concern somebody", err)
		}
	}
	out.Shown, out.Now = true, timestamppb.New(now)
	if out.Url, err = StatusURL(ctx, q, s.cfg.PublicURL); err != nil {
		return nil, s.fail(ctx, "see where the status page is", err)
	}
	for _, e := range k.entries {
		if !public(e) || e.EndsAt != nil && !e.EndsAt.After(now) || e.BeganAt.After(now.Add(tellBefore)) {
			continue
		}
		m := k.message(e)
		m.ConcernsYou = len(theirs) > 0 && (e.NodeID == nil || slices.Contains(theirs, *e.NodeID))
		out.Entries = append(out.Entries, m)
	}
	return out, nil
}

// ReadStatusDesk implements the StatusEditorService.
func (s *Service) ReadStatusDesk(ctx context.Context, _ *answersv1.ReadStatusDeskRequest) (*answersv1.ReadStatusDeskResponse, error) {
	q := s.store.Queries()
	now := s.cfg.Now()
	k, err := readStatus(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read how the servers are", err)
	}
	out := &answersv1.ReadStatusDeskResponse{Now: timestamppb.New(now), Shown: k.settings.Shown, ByItself: k.settings.ByItself, Url: ownStatusURL(s.cfg.PublicURL), Common: partMessages(commonParts(k.servers))}
	for _, v := range k.servers {
		out.Servers = append(out.Servers, &answersv1.StatusServer{Id: v.ID.String(), HostName: v.HostName, Name: v.Name, ShownAs: v.shownAs, Parts: partMessages(v.parts), Customers: uint32(v.Customers)}) //nolint:gosec // it counts
	}
	for _, e := range k.entries {
		out.Entries = append(out.Entries, &answersv1.DeskEntry{
			Entry: k.message(e), Found: e.Found, Shown: e.Shown, FalseAlarm: e.FalseAlarm, Email: e.Email, EmailedAt: stamp(e.EmailedAt), EmailedCustomers: uint32(e.EmailedCustomers), //nolint:gosec // it counts
		})
	}
	if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
		return nil, s.fail(ctx, "see whether emails can be sent", err)
	}
	p, err := q.GetStatusPlace(ctx)
	if err == nil {
		out.Place = placeMessage(p)
	} else if !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read which bucket has the status page", err)
	}
	return out, nil
}

// SaveStatusSettings implements the StatusEditorService.
func (s *Service) SaveStatusSettings(ctx context.Context, req *answersv1.SaveStatusSettingsRequest) (*answersv1.SaveStatusSettingsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	for raw, name := range req.GetNames() {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, form.Invalid("there is no such server")
		}
		if names[id], err = form.Line("a name for a server", name, 0, maxServerName); err != nil {
			return nil, err
		}
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		was, err := q.LockStatusSettings(ctx)
		if err != nil {
			return err
		}
		servers, err := q.ListStatusServers(ctx)
		if err != nil {
			return err
		}
		for id, name := range names {
			if !slices.ContainsFunc(servers, func(r db.ListStatusServersRow) bool { return r.ID == id }) {
				return form.Invalid("there is no such server")
			}
			if err := q.SetStatusName(ctx, db.SetStatusNameParams{NodeID: id, Name: name}); err != nil {
				return err
			}
		}
		if err := q.SetStatusSettings(ctx, db.SetStatusSettingsParams{Shown: req.GetShown(), ByItself: req.GetByItself()}); err != nil {
			return err
		}
		if req.GetShown() && !was.Shown {
			// What was before there was a page is not its business.
			if err := q.SetStatusLooked(ctx, s.cfg.Now()); err != nil {
				return err
			}
		}
		if req.GetShown() != was.Shown {
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: EventStatusMoved}); err != nil {
				return err
			}
		}
		_, err = audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionStatusSettingsSaved, ActorUserID: &by.User, ActorIP: &by.IP, TargetType: "status_settings",
			Details: map[string]string{"shown": strconv.FormatBool(req.GetShown()), "by_itself": strconv.FormatBool(req.GetByItself())},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "save the settings of the status page", err)
	}
	s.statusChanged()
	return &answersv1.SaveStatusSettingsResponse{}, nil
}

// statusTexts reads what somebody says, once in each language.
func statusTexts(in []*answersv1.StatusText) (english, german string, err error) {
	seen := map[string]string{}
	for _, t := range in {
		if _, twice := seen[t.GetLanguage()]; twice || !known(t.GetLanguage()) {
			return "", "", form.Invalid("write one text in each language")
		}
		if seen[t.GetLanguage()], err = form.Paragraphs("the text", t.GetText(), maxWords); err != nil {
			return "", "", err
		}
	}
	return seen["en"], seen["de"], nil
}

// about reads which server and what of it an entry is about.
func about(ctx context.Context, q *db.Queries, server string, parts []answersv1.StatusPart) (*uuid.UUID, []string, error) {
	servers, err := statusServers(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	var node *uuid.UUID
	has := commonParts(servers)
	if server != "" {
		id, err := uuid.Parse(server)
		i := slices.IndexFunc(servers, func(s statusServer) bool { return s.ID == id })
		if err != nil || i < 0 {
			return nil, nil, form.Invalid("choose a server")
		}
		node, has = &id, append(has, servers[i].parts...)
	} else {
		for _, s := range servers {
			has = append(has, s.parts...)
		}
	}
	var out []string
	for _, p := range statuspage.Parts {
		if !slices.Contains(parts, statusParts[p]) {
			continue
		}
		if !slices.Contains(has, p) {
			return nil, nil, form.Invalid("that server has nothing of the kind: %s", statuspage.PartName(p, "en"))
		}
		out = append(out, string(p))
	}
	if len(out) == 0 {
		return nil, nil, form.Invalid("choose what does not work")
	}
	return node, out, nil
}

// lockEntry returns an entry that nobody else changes meanwhile.
func lockEntry(ctx context.Context, q *db.Queries, raw string) (db.StatusEntry, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.StatusEntry{}, errNoEntry
	}
	e, err := q.LockStatusEntry(ctx, id)
	if store.IsNotFound(err) {
		return e, errNoEntry
	}
	return e, err
}

// details are what the audit log has of an entry.
func details(e db.StatusEntry, more ...string) map[string]string {
	out := map[string]string{"parts": strings.Join(e.Parts, ", "), "kind": "fault"}
	if e.Work {
		out["kind"] = "work"
	}
	for i := 0; i+1 < len(more); i += 2 {
		out[more[i]] = more[i+1]
	}
	return out
}

// SaveFault implements the StatusEditorService.
func (s *Service) SaveFault(ctx context.Context, req *answersv1.SaveFaultRequest) (*answersv1.SaveFaultResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	state, ok := map[answersv1.StatusState]string{answersv1.StatusState_STATUS_STATE_TROUBLE: "trouble", answersv1.StatusState_STATUS_STATE_AWAY: "away"}[req.GetState()]
	if !ok {
		return nil, form.Invalid("say whether it has trouble or is away")
	}
	english, german, err := statusTexts(req.GetTexts())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	began := now
	if t := req.GetBeganAt(); t != nil {
		began = t.AsTime()
	}
	if began.After(now) {
		return nil, form.Invalid("it has to have begun: for what comes, plan work")
	}
	out := &answersv1.SaveFaultResponse{Id: req.GetId()}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		node, parts, err := about(ctx, q, req.GetServerId(), req.GetParts())
		if err != nil {
			return err
		}
		e := db.StatusEntry{NodeID: node, Parts: parts, State: state, BeganAt: began}
		if out.Id == "" {
			if e.ID, err = q.AddStatusEntry(ctx, db.AddStatusEntryParams{NodeID: node, Parts: parts, State: state, BeganAt: began, Shown: true, Now: now}); err != nil {
				return err
			}
			out.Id = e.ID.String()
			if english+german != "" {
				if err := q.AddStatusWords(ctx, db.AddStatusWordsParams{EntryID: e.ID, At: now, English: english, German: german}); err != nil {
					return err
				}
			}
		} else {
			was, err := lockEntry(ctx, q, out.Id)
			if err != nil {
				return err
			}
			if was.Work {
				return errNoEntry
			}
			e.ID = was.ID
			if req.GetBeganAt() == nil {
				began = was.BeganAt
			}
			if was.EndsAt != nil && was.EndsAt.Before(began) {
				return form.Invalid("it has to begin before it ended")
			}
			if err := q.ChangeStatusEntry(ctx, db.ChangeStatusEntryParams{ID: e.ID, NodeID: node, Parts: parts, State: state, BeganAt: began, EndsAt: was.EndsAt}); err != nil {
				return err
			}
		}
		return by.Record(ctx, q, audit.ActionStatusSaved, "status_entry", e.ID, now, details(e, "state", state))
	})
	if err != nil {
		return nil, s.fail(ctx, "save a fault", err)
	}
	s.statusChanged()
	return out, nil
}

// SaveWork implements the StatusEditorService.
func (s *Service) SaveWork(ctx context.Context, req *answersv1.SaveWorkRequest) (*answersv1.SaveWorkResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	english, german, err := statusTexts(req.GetTexts())
	if err != nil {
		return nil, err
	}
	now, begins, ends := s.cfg.Now(), req.GetBeginsAt().AsTime(), req.GetEndsAt().AsTime()
	switch {
	case english+german == "":
		return nil, form.Invalid("say what you do, and what one notices of it")
	case req.GetBeginsAt() == nil || req.GetEndsAt() == nil:
		return nil, form.Invalid("say from when to when it goes")
	case !ends.After(begins):
		return nil, form.Invalid("it has to end after it begins")
	case ends.Sub(begins) > longest:
		return nil, form.Invalid("work can take 14 days at most")
	case !ends.After(now):
		return nil, form.Invalid("it is over already")
	}
	out := &answersv1.SaveWorkResponse{Id: req.GetId()}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		node, parts, err := about(ctx, q, req.GetServerId(), req.GetParts())
		if err != nil {
			return err
		}
		if ok, err := s.cfg.Emails(ctx, q); err != nil {
			return err
		} else if req.GetEmail() && !ok {
			return connect.NewError(connect.CodeFailedPrecondition, "there is no relay for emails: enter one in the settings, or do without the email")
		}
		e := db.StatusEntry{Work: true, NodeID: node, Parts: parts}
		if out.Id == "" {
			// What is worked on may not work at all.
			if e.ID, err = q.AddStatusEntry(ctx, db.AddStatusEntryParams{Work: true, NodeID: node, Parts: parts, State: "away", BeganAt: begins, EndsAt: &ends, Shown: true, Email: req.GetEmail(), Now: now}); err != nil {
				return err
			}
			out.Id = e.ID.String()
			if err := q.AddStatusWords(ctx, db.AddStatusWordsParams{EntryID: e.ID, At: now, English: english, German: german}); err != nil {
				return err
			}
		} else {
			was, err := lockEntry(ctx, q, out.Id)
			if err != nil {
				return err
			}
			if !was.Work {
				return errNoEntry
			}
			e.ID = was.ID
			if err := q.ChangeStatusEntry(ctx, db.ChangeStatusEntryParams{ID: e.ID, NodeID: node, Parts: parts, State: was.State, BeganAt: begins, EndsAt: &ends, Email: req.GetEmail() || was.EmailedAt != nil}); err != nil {
				return err
			}
			first, err := q.FirstStatusWords(ctx, e.ID)
			if err != nil {
				return err
			}
			if err := q.ChangeStatusWords(ctx, db.ChangeStatusWordsParams{ID: first.ID, English: english, German: german}); err != nil {
				return err
			}
			if req.GetAgain() && was.EmailedAt != nil {
				if err := q.SendWorkAgain(ctx, e.ID); err != nil {
					return err
				}
			}
		}
		return by.Record(ctx, q, audit.ActionStatusSaved, "status_entry", e.ID, now, details(e, "from", begins.UTC().Format(time.RFC3339), "until", ends.UTC().Format(time.RFC3339)))
	})
	if err != nil {
		return nil, s.fail(ctx, "save planned work", err)
	}
	s.statusChanged()
	return out, nil
}

// SayOnStatus implements the StatusEditorService.
func (s *Service) SayOnStatus(ctx context.Context, req *answersv1.SayOnStatusRequest) (*answersv1.SayOnStatusResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	english, german, err := statusTexts(req.GetTexts())
	if err != nil {
		return nil, err
	}
	if english+german == "" && !req.GetOver() {
		return nil, form.Invalid("write a text")
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		now := s.cfg.Now()
		e, err := lockEntry(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if english+german != "" {
			if err := q.AddStatusWords(ctx, db.AddStatusWordsParams{EntryID: e.ID, At: now, English: english, German: german}); err != nil {
				return err
			}
		}
		if req.GetOver() && (e.EndsAt == nil || e.EndsAt.After(now)) {
			if e.BeganAt.After(now) {
				return form.Invalid("it has not begun: delete it if it does not take place")
			}
			if err := q.EndStatusEntry(ctx, db.EndStatusEntryParams{ID: e.ID, At: now}); err != nil {
				return err
			}
		}
		return by.Record(ctx, q, audit.ActionStatusSaid, "status_entry", e.ID, now, details(e, "over", strconv.FormatBool(req.GetOver())))
	})
	if err != nil {
		return nil, s.fail(ctx, "say something on the status page", err)
	}
	s.statusChanged()
	return &answersv1.SayOnStatusResponse{}, nil
}

// JudgeFault implements the StatusEditorService.
func (s *Service) JudgeFault(ctx context.Context, req *answersv1.JudgeFaultRequest) (*answersv1.JudgeFaultResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		e, err := lockEntry(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if !e.Found {
			return form.Invalid("the staff wrote this down: delete it instead")
		}
		if err := q.JudgeStatusEntry(ctx, db.JudgeStatusEntryParams{ID: e.ID, Shown: req.GetShown(), FalseAlarm: req.GetFalseAlarm()}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionStatusJudged, "status_entry", e.ID, s.cfg.Now(), details(e, "shown", strconv.FormatBool(req.GetShown()), "false_alarm", strconv.FormatBool(req.GetFalseAlarm())))
	})
	if err != nil {
		return nil, s.fail(ctx, "judge a fault", err)
	}
	s.statusChanged()
	return &answersv1.JudgeFaultResponse{}, nil
}

// DeleteStatusEntry implements the StatusEditorService.
func (s *Service) DeleteStatusEntry(ctx context.Context, req *answersv1.DeleteStatusEntryRequest) (*answersv1.DeleteStatusEntryResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		now := s.cfg.Now()
		e, err := lockEntry(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if e.Found {
			return form.Invalid("Innkeeper found this: say that it is a false alarm instead")
		}
		var told int32
		if req.GetTell() && e.Work && e.EmailedAt != nil && e.EndsAt.After(now) {
			if told, err = s.tellOfWork(ctx, tx, q, e, true); err != nil {
				return err
			}
		}
		if err := q.DeleteStatusEntry(ctx, e.ID); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionStatusDeleted, "status_entry", e.ID, now, details(e, "told", strconv.Itoa(int(told))))
	})
	if err != nil {
		return nil, s.fail(ctx, "delete something from the status page", err)
	}
	s.statusChanged()
	return &answersv1.DeleteStatusEntryResponse{}, nil
}
