// SPDX-License-Identifier: AGPL-3.0-only

package programs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// lookEvery is how often keys are looked for that end soon.
const lookEvery = time.Hour

var levels = map[programv1.Level]string{programv1.Level_LEVEL_SEE: "see", programv1.Level_LEVEL_CHANGE: "see and change", programv1.Level_LEVEL_ALL: "all"}

// page is where people look after programs.
func (s *Service) page(of whose) string {
	if of.customer != nil && !of.ofReseller {
		return strings.TrimRight(s.cfg.PublicURL, "/") + "/panel/programs"
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/console/programs"
}

// newKeyText is what the owners read once there is a new key.
func (s *Service) newKeyText(by string, p *programv1.ProgramOfOthers, of whose) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s has made a key for the program “%s”. Whoever has it can do this, without a passkey:\n\n", by, p.GetName())
	names := map[string]string{}
	for _, a := range auth.ProgramAreas(auth.ForHost) {
		names[a.ID] = a.Name
	}
	for _, m := range p.GetMay() {
		fmt.Fprintf(&b, "- %s: %s\n", names[m.GetArea()], levels[m.GetLevel()])
	}
	if len(p.GetMay()) == 0 {
		b.WriteString("- nothing yet\n")
	}
	if p.GetProjectId() != "" {
		fmt.Fprintf(&b, "\nOnly in the project %s.\n", p.GetProjectName())
	}
	if len(p.GetOnlyFrom()) > 0 {
		fmt.Fprintf(&b, "\nOnly from %s.\n", strings.Join(p.GetOnlyFrom(), ", "))
	}
	fmt.Fprintf(&b, "\nIf nobody of you wanted that, stop the program here, and look who has access: %s\n", s.page(of))
	return b.String()
}

// endingText is what they read before a key ends.
func (s *Service) endingText(name, ending string, ends time.Time, of whose) string {
	return fmt.Sprintf("The key of the program “%s” that ends in %s is good until %s. After that, the program can do nothing.\n\n"+
		"A program can have two keys at a time. So make a new one, give it to the program, and then end the old one: %s\n\n"+
		"If nobody uses the program any more, there is nothing to do.\n", name, ending, ends.UTC().Format("2 January 2006, 15:04 UTC"), s.page(of))
}

// Run tells the owners of keys that end soon, and forgets old answers, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		if err := s.tellOfEnds(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "could not tell of keys that end", "error", err)
		}
		if err := s.store.Queries().ForgetOldProgramAnswers(ctx, s.cfg.Now().Add(-rememberFor)); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "could not forget old answers to programs", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) tellOfEnds(ctx context.Context) error {
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The nearest first: of a key that ends in two days, nobody has to hear that it does in two weeks.
		done := map[uuid.UUID]bool{}
		for i := len(toldBefore) - 1; i >= 0; i-- {
			days := toldBefore[i]
			keys, err := q.KeysThatEnd(ctx, db.KeysThatEndParams{Now: now, Before: now.AddDate(0, 0, int(days)), Days: days})
			if err != nil {
				return err
			}
			for _, k := range keys {
				if done[k.ProgramKey.ID] {
					continue
				}
				done[k.ProgramKey.ID] = true
				text := s.endingText(k.Name, k.ProgramKey.Ending, *k.ProgramKey.EndsAt, whose{k.CustomerID, k.OfReseller})
				if _, err := s.cfg.Tell(ctx, tx, q, k.CustomerID, "A key of the program “"+k.Name+"” ends soon", text); err != nil {
					return err
				}
				if err := q.SetKeyTold(ctx, db.SetKeyToldParams{ID: k.ProgramKey.ID, Days: days}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
