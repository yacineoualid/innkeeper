// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type GetCurrentUserResponse,
  HostingService,
  NodeRole,
  NodeService,
  PlanService,
  TeamService,
} from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import { Check, Circle } from "lucide-react";
import { can, Permission } from "../../lib/session.ts";
import { Feature, panelAddress, useInstallation } from "../../lib/setup.ts";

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
export function Checklist({ me, host }: { me: GetCurrentUserResponse | undefined; host: string }) {
  const installation = useInstallation().data;
  const canNodes = can(me, Permission.NodesRead);
  const canHosting = can(me, Permission.HostingRead);
  const canStaff = can(me, Permission.StaffRead);
  const customers = installation?.features.includes(Feature.Customers) ?? false;
  const canPlans = customers && can(me, Permission.PlansRead);
  const nodes = useQuery(NodeService.method.listNodes, {}, { enabled: canNodes });
  const accounts = useQuery(HostingService.method.listAccounts, {}, { enabled: canHosting });
  const plans = useQuery(PlanService.method.listPlans, {}, { enabled: canPlans });
  const members = useQuery(TeamService.method.listMembers, {}, { enabled: canStaff });
  const invitations = useQuery(TeamService.method.listInvitations, {}, { enabled: canStaff });

  const items: Item[] = [];
  if (can(me, Permission.SettingsRead)) {
    const address = panelAddress(host);
    items.push({
      label: "Give the panel a domain of its own",
      hint: {
        own: `It is at ${host}.`,
        free: `${host} is a name of a free service that Innkeeper does not run. Settings says how.`,
        none: "It has no address, and is reached through an SSH tunnel. Settings says how.",
      }[address],
      to: "/console/settings",
      done: address === "own",
    });
  }
  if (canNodes) {
    items.push({
      label: "Add a web server",
      hint: "This server, or another one that joins with the web role.",
      to: "/console/servers",
      done: nodes.data?.nodes.some((n) => n.roles.includes(NodeRole.WEB)) ?? false,
    });
  }
  if (canPlans) {
    items.push({
      label: "Make your plans",
      hint: "What a project may have and use. There are three to begin with.",
      to: "/console/plans",
      done: (plans.data?.plans.length ?? 0) > 0,
    });
  }
  if (canHosting) {
    // Where customers have accounts, staff make them in the console.
    items.push({
      ...(customers
        ? {
            label: "Create a hosting account",
            hint: "A Linux user with limits on CPU, memory and processes.",
            to: "/console/accounts",
          }
        : {
            label: "Make a project",
            hint: "A place for sites and apps, apart from other projects.",
            to: "/panel",
          }),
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
