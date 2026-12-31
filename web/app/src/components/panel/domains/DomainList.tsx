// SPDX-License-Identifier: AGPL-3.0-only

import { DnssecState, type Subscription, ZoneState, ZoneUse } from "@innkeeper/api";
import { Badge, needButton, OnLamp, thingLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { AppWindow, ArrowRight, ChevronRight, Mail } from "lucide-react";
import type { ReactNode } from "react";
import { type DomainRow, untilWhen, waitsForThem, whereItLeads } from "../../../lib/domainList.ts";
import { capital, inWords } from "../../../lib/format.ts";
import { moneyText } from "../../../lib/money.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { periods } from "../../../lib/sales.ts";
import { describeZoneState } from "../../../lib/zones.ts";
import { badgeOf } from "../../domains/OwnDomains.tsx";

/** What a contract costs each time, such as "€14.90 a year". With the tax that they pay. */
export function eachTime(s: Subscription | undefined): string {
  const money = s?.pays?.gross ?? s?.agreed ?? s?.price?.amount;
  if (!s?.price || !money || money.units === 0n) return "";
  const after = periods.find((p) => p.value === s.price?.period)?.after;
  return after ? `${moneyText(money)} ${after}` : "";
}

/** What is not as it should be with a domain, or on its way: beside whether it leads here. */
export function DomainBadges({ row }: { row: DomainRow }) {
  const leads = whereItLeads(row);
  const own = row.own && badgeOf(row.own);
  const { zone: z } = row;
  const state = z && z.state !== ZoneState.READY ? describeZoneState(z.state) : undefined;
  return (
    <>
      <Badge tone={leads.tone}>{leads.label}</Badge>
      {own && own.tone !== "success" && own.tone !== "neutral" && (
        <Badge tone={own.tone}>{own.text}</Badge>
      )}
      {state && <Badge tone={state.tone}>{state.label}</Badge>}
      {z?.dnssec?.state === DnssecState.WRONG && z.use === ZoneUse.USED && (
        <Badge tone="danger">DNSSEC does not fit</Badge>
      )}
    </>
  );
}

const list = (all: string[]) =>
  all.length < 2 ? (all[0] ?? "") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`;

/** What uses a domain, a line for each kind. */
export function usesOf(row: DomainRow): { id: string; icon: ReactNode; text: string }[] {
  const size = { size: 18, "aria-hidden": true, className: "shrink-0 text-fg-muted" } as const;
  const many = row.sites.length > 3 ? `${inWords(row.sites.length)} sites` : list(row.sites);
  return [
    ...(row.sites.length > 0
      ? [
          {
            id: "sites",
            icon: <AppWindow {...size} />,
            text: row.waits ? `${many}, waiting` : many,
          },
        ]
      : []),
    ...(row.onTo ? [{ id: "on", icon: <ArrowRight {...size} />, text: `On to ${row.onTo}` }] : []),
    ...(row.mail
      ? [
          {
            id: "mail",
            icon: <Mail {...size} />,
            text:
              row.mailboxes === 0
                ? "Mail, without a mailbox"
                : row.mailboxes === 1
                  ? "One mailbox"
                  : `${inWords(row.mailboxes)} mailboxes`,
          },
        ]
      : []),
  ].map((u) => ({ ...u, text: capital(u.text) }));
}

/** The domains of a project, however they came here: one line of a list for each. */
export function DomainList({
  projectId,
  rows,
  contracts,
  knows,
}: {
  projectId: string;
  rows: DomainRow[];
  /** What they pay for, if they may see that. */
  contracts: Subscription[];
  /** Whether they may know until when a domain is theirs. */
  knows: boolean;
}) {
  return (
    <ul aria-label="Domains" className="flex flex-col gap-3.5">
      {rows.map((row) => {
        const costs = row.own && eachTime(contracts.find((s) => s.id === row.own?.subscriptionId));
        const until = untilWhen(row, knows);
        const uses = usesOf(row);
        return (
          <li
            key={row.name}
            className="relative flex flex-wrap items-center gap-x-6 gap-y-3 rounded-xl border border-line bg-surface px-5 py-4 text-sm"
          >
            <div className="flex min-w-0 flex-[2_1_18rem] flex-col gap-1">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <h2 className="text-lg font-semibold">
                  <Link
                    to={projectPath}
                    params={{ ...sectionParams(projectId, "domains"), item: row.name }}
                    className={thingLink}
                  >
                    {row.name}
                  </Link>
                </h2>
                <DomainBadges row={row} />
              </div>
              {until && (
                <p className="text-fg-muted">
                  {costs && until.endsWith("renews by itself.")
                    ? until.replace(/\.$/, `, for ${costs}.`)
                    : until}
                </p>
              )}
            </div>
            {uses.length > 0 && (
              <ul
                aria-label={`What uses ${row.name}`}
                className="flex flex-[1_1_13rem] flex-col gap-1"
              >
                {uses.map((u) => (
                  <li key={u.id} className="flex items-center gap-2.5">
                    {u.icon}
                    <span className="min-w-0 [overflow-wrap:anywhere]">{u.text}</span>
                  </li>
                ))}
              </ul>
            )}
            <ChevronRight aria-hidden size={18} className="shrink-0 text-fg-muted max-sm:hidden" />
          </li>
        );
      })}
    </ul>
  );
}

/** Those that a site waits for: somebody has to enter our name servers where they registered them. */
export function WaitForThem({ projectId, rows }: { projectId: string; rows: DomainRow[] }) {
  const waiting = rows.filter(waitsForThem);
  const [first] = waiting;
  if (!first) return null;
  const names = waiting.map((r) => r.name);
  return (
    <OnLamp
      title={`${list(names.length > 3 ? [...names.slice(0, 2), `${inWords(names.length - 2)} more`] : names)} ${names.length === 1 ? "does" : "do"} not lead here yet`}
    >
      <div className="-mt-3 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <p className="min-w-0 flex-[1_1_20rem]">
          Where you registered {names.length === 1 ? "it" : "them"}, the name servers have to be
          changed.
        </p>
        <Link
          to={projectPath}
          params={{ ...sectionParams(projectId, "domains"), item: first.name }}
          className={needButton}
        >
          What to change
        </Link>
      </div>
    </OnLamp>
  );
}
