// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a model gets to see at the support desk (ADR-0056). A ticket is written by a stranger,
// and a model does what texts tell it. So for an answer it sees nothing that whoever reads the
// answer could not read themselves, and the control plane holds it to that.

// eyes are those of a customer: a look at their panel.
type eyes struct {
	look string
	end  func()
}

// eyesFor begins to look as whoever reads the answers to a ticket. If nobody knows who wrote it,
// there is nothing to look at, and no eyes.
func (s *Service) eyesFor(ctx context.Context, t db.AiTicketRow) (*eyes, error) {
	if t.Ticket.CustomerID == nil {
		return nil, nil
	}
	var project *uuid.UUID
	if t.Guests {
		// Somebody among them is only let into this one.
		if project = t.Ticket.ProjectID; project == nil {
			return nil, nil
		}
	}
	look, err := s.cfg.Look(ctx, *t.Ticket.CustomerID, project, "Ticket "+t.Ticket.Number+": a language model drafts an answer", answerWithin)
	if err != nil {
		return nil, err
	}
	return &eyes{look: look, end: func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.cfg.EndLook(ctx, look); err != nil {
			s.log.ErrorContext(ctx, "end a look at a customer's panel", "error", err)
		}
	}}, nil
}
