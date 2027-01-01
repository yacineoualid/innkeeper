// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  type FindResponseSchema,
  FindService,
  FoundKind,
  type FoundSchema,
  FoundState,
  InvoiceState,
  TicketState,
} from "@innkeeper/api";
import { fitOf, plain } from "../../src/lib/find.tsx";
import { ago, busy, customers, dayIn, euro, GB, minute, planOf, servers } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { asCustomer } from "../visitor.ts";
import { down, mailboxes, sitesOf } from "./hosting.ts";
import { bills } from "./money.ts";
import { tickets } from "./support.ts";

type Thing = MessageInitShape<typeof FoundSchema>;

const { UP, DOWN, LEADS_HERE, PAID, NOT_PAID, OVERDUE, WAITS, ANSWERED, CLOSED } = FoundState;

/** All that there is in the town, with whose it is and what else it is called. */
function things(): (Thing & { of?: string; also?: string })[] {
  return [
    ...customers.map((c) => ({
      kind: FoundKind.CUSTOMER,
      id: c.id,
      name: c.name,
      count: sitesOf(c.project).sites.length,
      plan: c.plan.charAt(0).toUpperCase() + c.plan.slice(1),
      of: c.id,
    })),
    ...customers.map((c) => ({
      kind: FoundKind.PERSON,
      id: c.email,
      name: c.owner,
      detail: c.email,
      also: c.email,
      of: c.id,
    })),
    ...customers.flatMap((c) =>
      sitesOf(c.project).sites.map((s) => {
        const domain = s.domains.find((d) => d.primary)?.name ?? "";
        return {
          kind: FoundKind.SITE,
          id: s.id,
          name: s.name,
          projectId: c.project,
          detail: domain,
          also: domain,
          state: down.has(s.id) ? DOWN : UP,
          of: c.id,
        };
      }),
    ),
    ...customers.map((c) => ({
      kind: FoundKind.DOMAIN,
      id: `z-${c.id}`,
      name: `${c.id}.example`,
      projectId: c.project,
      state: LEADS_HERE,
      of: c.id,
    })),
    ...mailboxes.map((m) => ({
      kind: FoundKind.MAILBOX,
      id: m.id,
      name: m.address,
      projectId: "annas-tulips",
      usedBytes: m.usedBytes,
      sizeBytes: m.sizeBytes,
      of: "annas-tulips",
    })),
    ...tickets.map((t) => ({
      kind: FoundKind.TICKET,
      id: t.id,
      name: t.subject,
      also: t.number,
      state:
        t.state === TicketState.OPEN ? WAITS : t.state === TicketState.CLOSED ? CLOSED : ANSWERED,
      at: t.since,
      of: t.customerId,
    })),
    ...bills.map((b) => ({
      kind: FoundKind.BILL,
      id: b.id,
      name: b.number,
      at: b.issuedOn,
      amount: b.gross,
      state:
        b.state === InvoiceState.SETTLED
          ? PAID
          : b.state === InvoiceState.OVERDUE
            ? OVERDUE
            : NOT_PAID,
      of: b.customerId,
    })),
    ...servers.map((s) => ({
      kind: FoundKind.SERVER,
      id: s.id,
      name: s.id,
      also: s.address,
      state: UP,
      ...((busy[s.id]?.[2] ?? 0) > 80 && { fullAt: dayIn(9) }),
    })),
  ];
}

const called: Partial<Record<FoundKind, RegExp>> = {
  [FoundKind.SITE]: /^(web)?sites?$/,
  [FoundKind.DOMAIN]: /^domains?$/,
  [FoundKind.MAILBOX]: /^(e?mail|mailbox(es)?)$/,
  [FoundKind.TICKET]: /^tickets?$/,
  [FoundKind.BILL]: /^(bills?|invoices?)$/,
};
const forCustomers = new Set([
  FoundKind.SITE,
  FoundKind.DOMAIN,
  FoundKind.MAILBOX,
  FoundKind.TICKET,
  FoundKind.BILL,
]);
/** What a customer's page begins with, before anybody has typed. */
const first = new Set([FoundKind.SITE, FoundKind.DOMAIN, FoundKind.TICKET]);

/** As the server does it (internal/find), in short: what fits, the best first. */
function find(typed: string, within: string): Thing[] {
  const mine = asCustomer();
  const all = plain(typed).split(/\s+/).filter(Boolean);
  const found = things().flatMap(({ of, also, ...t }): Thing[] => {
    const kind = t.kind ?? FoundKind.UNSPECIFIED;
    if (mine && (of !== mine.id || !forCustomers.has(kind))) return [];
    if (within && (of !== within || kind === FoundKind.CUSTOMER)) return [];
    if (within && all.length === 0) return first.has(kind) && t.state !== CLOSED ? [t] : [];
    const words = all.filter((w) => !called[kind]?.test(w));
    if (words.length === 0) return mine || within ? [{ ...t, fit: 3 }] : [];
    const c = customers.find((x) => x.id === of);
    const fit = fitOf(words, `${t.name} ${also ?? ""}`, mine ? "" : c?.name);
    if (fit === undefined) return [];
    return [{ ...t, fit, customerId: of ?? "", customer: mine ? "" : (c?.name ?? "") }];
  });
  const many = new Map<unknown, number>();
  return found
    .sort((a, b) => (a.fit ?? 3) - (b.fit ?? 3))
    .filter((t) => {
      const n = (many.get(t.kind) ?? 0) + 1;
      many.set(t.kind, n);
      return n <= ((t.fit ?? 3) < 3 || within ? 6 : 3);
    });
}

export function finding(): Made[] {
  return [
    made(FindService, {
      glanceAtCustomers: () => ({
        customers: customers.map((c) => {
          const sites = c.project ? sitesOf(c.project).sites : [];
          const waits = tickets.filter(
            (t) => t.customerId === c.id && t.state === TicketState.OPEN,
          );
          const late = bills.filter(
            (b) => b.customerId === c.id && b.state === InvoiceState.OVERDUE,
          );
          const owed = bills
            .filter((b) => b.customerId === c.id)
            .reduce((sum, b) => sum + Number(b.owed?.units ?? 0n), 0);
          const broken = sites.filter((s) => down.has(s.id)).length;
          const plan = planOf(c.plan);
          return {
            customerId: c.id,
            plans: c.project ? [plan.name] : [],
            domains: c.id === "annas-tulips" ? 2 : c.id === "studio-kern" ? 4 : 0,
            projects: c.project ? 1 : 0,
            sites: sites.length,
            down: broken,
            downSince: broken > 0 ? ago(41 * minute) : undefined,
            waiting: waits.length,
            waitingSince: waits[0]?.since,
            monthly: c.project ? [euro(plan.month)] : [],
            owed: owed > 0 ? [euro(owed)] : [],
            lateSince: late[0]?.dueOn,
          };
        }),
      }),
      find: ({ words, customerId }): MessageInitShape<typeof FindResponseSchema> => {
        if (!asCustomer() && /^\d+(\.\d+){3}$/.test(words)) {
          const out = words.startsWith("198.51.100.");
          return {
            found: [
              {
                kind: FoundKind.ADDRESS,
                name: words,
                state: out ? FoundState.SHUT_OUT : FoundState.NOT_SHUT_OUT,
                ...(out && { id: words, at: ago(20 * minute), count: 14, detail: "fra-1" }),
              },
            ],
          };
        }
        const c = customers.find((x) => x.id === customerId);
        const theirs = bills.filter((b) => b.customerId === customerId);
        const open = tickets.filter(
          (t) => t.customerId === customerId && t.state === TicketState.OPEN,
        );
        return {
          found: find(words, customerId),
          inside: c && {
            sites: sitesOf(c.project).sites.length,
            mailboxes: 3,
            mailBytes: (5n * GB) / 2n,
            bills: theirs.length,
            unpaid: theirs.filter((b) => b.state !== InvoiceState.SETTLED).length,
            waiting: open.length,
            waitingSince: open[0]?.since,
            projects: [
              {
                id: c.project,
                name: c.project,
                plan: c.plan.charAt(0).toUpperCase() + c.plan.slice(1),
              },
            ],
          },
        };
      },
    }),
  ];
}
