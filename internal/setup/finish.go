// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// FinishSetup checks the answers, stores the profile, sets this server's
// roles and marks setup finished, in one transaction.
func (s *Service) FinishSetup(ctx context.Context, _ *setupv1.FinishSetupRequest) (*setupv1.FinishSetupResponse, error) {
	who, err := actorOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	var (
		a      *setupv1.SetupAnswers
		server *db.Node
		roles  string
	)
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if row.SetupFinishedAt != nil {
			return errFinished
		}
		if a, err = readAnswers(row.Answers); err != nil {
			return err
		}
		set, err := secretsSet(ctx, q)
		if err != nil {
			return err
		}
		if iss := issues(a, set); len(iss) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
				"setup needs %d more answer(s) before it can finish; first: %s", len(iss), iss[0].GetMessage()))
		}
		profile := profileID(ProfileOf(a.GetPurpose(), a.GetHostingModel()))

		servers, err := q.ControlNodes(ctx)
		if err != nil {
			return err
		}
		if len(servers) > 0 {
			server = &servers[0]
			if roles, err = s.setRoles(ctx, q, who, server, a); err != nil {
				return err
			}
		}
		if n, err := q.FinishSetup(ctx, db.FinishSetupParams{Profile: profile, Now: now}); err != nil {
			return err
		} else if n != 1 {
			return errFinished
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSetupFinished, ActorUserID: who.UserID, ActorIP: who.IP,
			TargetType: "installation", TargetID: "setup",
			Details: map[string]string{"profile": profile, "source": who.Source},
		})
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, []string{"finished"})
	})
	if err != nil {
		return nil, s.fail(ctx, "finish setup", err)
	}
	s.log.InfoContext(ctx, "setup finished", "profile", profileID(ProfileOf(a.GetPurpose(), a.GetHostingModel())))
	st, err := s.state(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read setup", err)
	}
	return &setupv1.FinishSetupResponse{Setup: st, Items: s.appliedItems(a, server, roles)}, nil
}

// setRoles gives server the roles in the answers, if any, and returns its
// roles as a list. A server keeps the web role while it has hosting
// accounts.
func (s *Service) setRoles(ctx context.Context, q *db.Queries, who Actor, server *db.Node, a *setupv1.SetupAnswers) (string, error) {
	if len(a.GetRoles()) == 0 {
		return strings.Join(server.Roles, ", "), nil
	}
	want, err := nodes.RoleIDsOf(append(a.GetRoles(), nodev1.NodeRole_NODE_ROLE_CONTROL))
	if err != nil {
		return "", err
	}
	list := strings.Join(want, ", ")
	if slices.Equal(want, server.Roles) {
		return list, nil
	}
	if slices.Contains(server.Roles, "web") && !slices.Contains(want, "web") {
		n, err := q.CountNodeAccounts(ctx, server.ID)
		if err != nil {
			return "", err
		}
		if n > 0 {
			return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
				"%s has %d hosting account(s), so it keeps the web role; choose the web role in Roles", server.Name, n))
		}
	}
	if err := q.SetNodeRoles(ctx, db.SetNodeRolesParams{Roles: want, ID: server.ID}); err != nil {
		return "", err
	}
	_, err = audit.Append(ctx, q, s.cfg.Now(), audit.Event{
		Action: audit.ActionNodeRolesChanged, ActorUserID: who.UserID, ActorIP: who.IP,
		TargetType: "node", TargetID: server.ID.String(),
		Details: map[string]string{
			"name": server.Name, "from": strings.Join(server.Roles, ","), "to": strings.Join(want, ","),
		},
	})
	server.Roles = want
	return list, err
}

// panelItem says where the panel is.
func (s *Service) panelItem() *setupv1.AppliedItem {
	name := s.panelName()
	switch {
	case name == "":
		return &setupv1.AppliedItem{
			Title:  "The panel's address",
			Detail: "The panel has none, and is reached through an SSH tunnel. To give it one, run the installer again on the server with --domain.",
		}
	case strings.HasSuffix(name, "."+site.PreviewZone):
		return &setupv1.AppliedItem{
			Title: "The panel's address", Applied: true,
			Detail: s.cfg.PublicURL + ", a name of the free service " + site.PreviewZone + ". With a domain of your own, run the installer again on the server with --domain.",
		}
	}
	return &setupv1.AppliedItem{Title: "The panel's address", Applied: true, Detail: s.cfg.PublicURL + "."}
}

// appliedItems says what finishing setup did, and what later versions will do
// with the answers.
func (s *Service) appliedItems(a *setupv1.SetupAnswers, server *db.Node, roles string) []*setupv1.AppliedItem {
	p := ProfileOf(a.GetPurpose(), a.GetHostingModel())
	items := []*setupv1.AppliedItem{{
		Title: "Setup profile", Applied: true,
		Detail: profileName(p) + ": the console shows the sections this profile uses.",
	}}
	if server != nil {
		items = append(items, &setupv1.AppliedItem{
			Title: "Roles of this server", Applied: true, Detail: server.Name + " has the roles " + roles + ".",
		})
	} else {
		items = append(items, &setupv1.AppliedItem{
			Title: "Roles of this server",
			Detail: "No server has joined with the control role yet, so no roles were set. " +
				"Join this server's agent, then set its roles on the Servers page.",
		})
	}
	id := a.GetIdentity()
	items = append(items, s.panelItem())
	if id.GetNameservers() == setupv1.Nameservers_NAMESERVERS_OWN {
		items = append(items, &setupv1.AppliedItem{
			Title:  "Nameservers",
			Detail: strings.Join(id.GetNameserverNames(), " and ") + " start serving DNS in a later version. Until then, add the records that the panel shows at your DNS provider.",
		})
	} else {
		items = append(items, &setupv1.AppliedItem{
			Title: "Nameservers", Applied: true,
			Detail: "An external DNS provider serves your zones; the panel will show the records to add.",
		})
	}
	if relay := a.GetEmail().GetHost(); relay != "" {
		items = append(items, &setupv1.AppliedItem{
			Title: "Email", Applied: true, Detail: "Emails to owners and system administrators go through " + relay + ". Settings has a button to try it.",
		})
	} else {
		items = append(items, &setupv1.AppliedItem{
			Title: "Email", Detail: "There is no relay, so nobody is written to when something is wrong. You can add one in Settings.",
		})
	}
	switch a.GetBackups().GetTarget() {
	case setupv1.BackupTarget_BACKUP_TARGET_NONE:
		items = append(items, &setupv1.AppliedItem{
			Title: "Backups", Applied: true, Detail: "No backups for now. You can choose a target in Settings.",
		})
	case setupv1.BackupTarget_BACKUP_TARGET_REMOTE:
		items = append(items, &setupv1.AppliedItem{
			Title: "Backups", Detail: "Backups over SSH come in a later version. Until then, nothing is backed up: you can choose a directory or a bucket in Settings.",
		})
	default:
		items = append(items, &setupv1.AppliedItem{
			Title: "Backups", Applied: true, Detail: "Every project is backed up each night to the place you chose.",
		})
	}
	if commercial(a) {
		items = append(items, &setupv1.AppliedItem{
			Title:  "Business details",
			Detail: "Invoices, tax and the storefront use them in a later version.",
		})
	}
	if a.GetAi().GetProvider() == setupv1.AiProvider_AI_PROVIDER_NONE {
		items = append(items, &setupv1.AppliedItem{
			Title: "AI", Applied: true, Detail: "No AI provider. AI features stay hidden.",
		})
	} else {
		items = append(items, &setupv1.AppliedItem{
			Title: "AI", Detail: "AI features come in a later version.",
		})
	}
	return items
}
