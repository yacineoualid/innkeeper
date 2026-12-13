// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type GetCurrentUserResponse,
  HostingService,
  NodeRole,
  NodeService,
  TeamService,
} from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import { Check, Circle } from "lucide-react";
import { can, Permission } from "../../lib/session.ts";

interface Item {
  label: string;
  hint: string;
  to: string;
  done: boolean;
}

/**
 * The first things to do after setup, each ticked once done. Only items
 * the user's role can see are listed.
 */
export function Checklist({ me }: { me: GetCurrentUserResponse | undefined }) {
  const canNodes = can(me, Permission.NodesRead);
  const canHosting = can(me, Permission.HostingRead);
  const canStaff = can(me, Permission.StaffRead);
  const nodes = useQuery(NodeService.method.listNodes, {}, { enabled: canNodes });
  const accounts = useQuery(HostingService.method.listAccounts, {}, { enabled: canHosting });
  const members = useQuery(TeamService.method.listMembers, {}, { enabled: canStaff });
  const invitations = useQuery(TeamService.method.listInvitations, {}, { enabled: canStaff });

  const items: Item[] = [];
  if (canNodes) {
    items.push({
      label: "Add a web server",
      hint: "This server, or another one that joins with the web role.",
      to: "/console/servers",
      done: nodes.data?.nodes.some((n) => n.roles.includes(NodeRole.WEB)) ?? false,
    });
  }
  if (canHosting) {
    items.push({
      label: "Create a hosting account",
      hint: "A Linux user with limits on CPU, memory and processes.",
      to: "/console/accounts",
      done: (accounts.data?.accounts.length ?? 0) > 0,
    });
  }
  if (canStaff) {
    items.push({
      label: "Invite your team",
      hint: "Each person signs in with their own passkey and role.",
      to: "/console/staff",
      done:
        (members.data?.members.length ?? 0) > 1 || (invitations.data?.invitations.length ?? 0) > 0,
    });
  }
  if (items.length === 0) {
    return <p className="text-fg-muted">Your role has nothing to set up here.</p>;
  }
  return (
    <ul className="flex flex-col gap-3">
      {items.map((it) => (
        <li key={it.label} className="flex items-start gap-3">
          {it.done ? (
            <Check aria-hidden size={18} className="mt-0.5 shrink-0 text-success-fg" />
          ) : (
            <Circle aria-hidden size={18} className="mt-0.5 shrink-0 text-fg-muted" />
          )}
          <div className="flex flex-col">
            <Link to={it.to} className="font-medium underline-offset-4 hover:underline">
              {it.label}
            </Link>
            <span className="text-sm text-fg-muted">
              {it.done ? "Done. " : ""}
              {it.hint}
            </span>
          </div>
        </li>
      ))}
    </ul>
  );
}
