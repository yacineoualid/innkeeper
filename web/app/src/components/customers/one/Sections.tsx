// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type Account,
  BuyerService,
  type Customer,
  DeskService,
  InvoiceKind,
  InvoiceService,
  PaymentService,
  SubscriptionService,
  type Ticket,
} from "@innkeeper/api";
import { Badge, Card, Facts, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { languageName } from "../../../lib/billing.ts";
import { onDay, planOf, sums } from "../../../lib/customers.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { calendarDay } from "../../../lib/format.ts";
import { addressOf } from "../../../lib/glance.ts";
import { priceParts } from "../../../lib/having.ts";
import { describeState } from "../../../lib/hosting.ts";
import { moneyText } from "../../../lib/money.ts";
import type { CustomerPart } from "../../../lib/oneCustomer.ts";
import { lookOf, whatFor } from "../../../lib/ownBills.ts";
import { siteParams } from "../../../lib/projects.ts";
import { countryName } from "../../../lib/taxes.ts";
import { deskState } from "../../../lib/tickets.ts";
import { useSites } from "../../panel/first/useSites.ts";

/** So many of each are on a customer's first page. */
const few = 3;

/** A way to all of a part. */
export function ToPart({
  customerId,
  part,
  children,
}: {
  customerId: string;
  part: CustomerPart;
  children: ReactNode;
}) {
  return (
    <Link
      to="/console/customers/$customerId/$part"
      params={{ customerId, part }}
      className={`text-sm ${textLink}`}
    >
      {children}
    </Link>
  );
}

const row = "flex flex-wrap items-center gap-x-4 gap-y-1.5 py-3 first:pt-0 last:pb-0";
const list = "divide-y divide-line";

/** Their projects, each with its sites: what does not work says so. */
export function TheirProjects({
  customer: c,
  projects,
  canCreate,
}: {
  customer: Customer;
  projects: Account[] | undefined;
  canCreate: boolean;
}) {
  const shown = projects?.slice(0, few) ?? [];
  const more = (projects?.length ?? 0) - shown.length;
  return (
    <Card
      title="Projects and sites"
      actions={
        <ToPart customerId={c.id} part="projects">
          {more > 0
            ? `All ${projects?.length}`
            : canCreate
              ? "New one, or move one"
              : "All about them"}
        </ToPart>
      }
    >
      {projects?.length === 0 && <p className="text-fg-muted">No projects yet.</p>}
      {shown.length > 0 && (
        <ul aria-label="Projects" className={list}>
          {shown.map((p) => (
            <Project key={p.id} project={p} />
          ))}
        </ul>
      )}
    </Card>
  );
}

function Project({ project: p }: { project: Account }) {
  const { sites } = useSites(p.id);
  const state = describeState(p.state);
  return (
    <li className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Link
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: p.id }}
          className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline"
        >
          {p.name}
        </Link>
        <span className="text-fg-muted">{planOf(p)}</span>
        {state.tone !== "success" && <Badge tone={state.tone}>{state.label}</Badge>}
      </div>
      {sites && sites.length > 0 && (
        <ul aria-label={`Sites of ${p.name}`} className="flex flex-col gap-1.5">
          {sites.slice(0, 6).map(({ site, is }) => (
            <li key={site.id} className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <Link
                to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                params={siteParams(site)}
                className="underline underline-offset-4 [overflow-wrap:anywhere]"
              >
                {addressOf(site) || site.name}
              </Link>
              <Badge tone={is.tone}>{is.label}</Badge>
            </li>
          ))}
          {sites.length > 6 && <li className="text-fg-muted">And {sites.length - 6} more</li>}
        </ul>
      )}
      {sites?.length === 0 && <p className="text-fg-muted">No site yet.</p>}
    </li>
  );
}

/** What they have from whoever looks after them, and what that costs. */
export function TheirProducts({ customer: c, canSell }: { customer: Customer; canSell: boolean }) {
  const { data, error } = useQuery(SubscriptionService.method.listSubscriptions, {
    customerId: c.id,
  });
  const now = data?.subscriptions.filter((s) => !s.endedAt) ?? [];
  return (
    <Card
      title="What they have"
      actions={
        <ToPart customerId={c.id} part="products">
          {canSell ? "Sell, change or end something" : "All about it"}
        </ToPart>
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && now.length === 0 && <p className="text-fg-muted">Nothing yet.</p>}
      {now.length > 0 && (
        <ul aria-label="What they have" className={list}>
          {now.slice(0, 2 * few).map((s) => {
            const price = priceParts(s);
            return (
              <li key={s.id} className={row}>
                <div className="min-w-0 flex-[1_1_14rem]">
                  <p className="font-semibold [overflow-wrap:anywhere]">{s.productName}</p>
                  <p className="text-fg-muted">
                    {s.endsOn
                      ? `Ends on ${onDay(s.endsOn)}`
                      : s.billedTo
                        ? `Billed until ${onDay(s.billedTo)}`
                        : "Not billed yet"}
                  </p>
                </div>
                {price && (
                  <span className="tabular-nums">
                    <span className="font-medium">{price.amount}</span> {price.after}
                  </span>
                )}
              </li>
            );
          })}
          {now.length > 2 * few && (
            <li className="pt-3 text-fg-muted">And {now.length - 2 * few} more</li>
          )}
        </ul>
      )}
    </Card>
  );
}

/** What they owe, and their last bills. */
export function TheirBills({ customer: c, canBill }: { customer: Customer; canBill: boolean }) {
  const at = { customerId: c.id };
  const account = useQuery(PaymentService.method.readAccount, at);
  const bills = useQuery(InvoiceService.method.listInvoices, at);
  const error = account.error ?? bills.error;
  const issued = bills.data?.invoices.filter((i) => i.issuedOn) ?? [];
  const drafts = (bills.data?.invoices.length ?? 0) - issued.length;
  const owed = account.data?.balances.flatMap((b) => (b.owed && b.owed.units > 0n ? [b.owed] : []));
  const credit = account.data?.balances.flatMap((b) =>
    b.credit && b.credit.units > 0n ? [b.credit] : [],
  );
  return (
    <Card
      title="Bills"
      description={
        account.data &&
        [
          owed && owed.length > 0 ? `They owe ${sums(owed)}.` : "They owe nothing.",
          credit && credit.length > 0 && `They have ${sums(credit)} of credit.`,
          drafts > 0 && (drafts === 1 ? "One is a draft." : `${drafts} are drafts.`),
        ]
          .filter(Boolean)
          .join(" ")
      }
      actions={
        <ToPart customerId={c.id} part="bills">
          {canBill ? "All, and a new one" : "All of them"}
        </ToPart>
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {bills.data && issued.length === 0 && <p className="text-fg-muted">None yet.</p>}
      {issued.length > 0 && (
        <ul aria-label="Their last bills" className={list}>
          {issued.slice(0, few).map((i) => {
            const look = lookOf(i);
            return (
              <li key={i.id} className={row}>
                <div className="min-w-0 flex-[1_1_14rem]">
                  <Link
                    to="/console/bills/$customerId/$invoiceId"
                    params={{ customerId: c.id, invoiceId: i.id }}
                    className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline"
                  >
                    {i.number}
                  </Link>
                  <p className="text-fg-muted [overflow-wrap:anywhere]">
                    {[i.issuedOn && calendarDay(i.issuedOn), whatFor(i)].filter(Boolean).join(". ")}
                  </p>
                </div>
                {look && (
                  <span className={look.tone === "bad" ? "text-danger-fg" : "text-fg-muted"}>
                    {look.label}
                  </span>
                )}{" "}
                <span className="font-medium tabular-nums">
                  {i.gross &&
                    `${i.kind === InvoiceKind.CREDIT_NOTE ? "–" : ""}${moneyText(i.gross)}`}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

/** What they asked last. */
export function TheirTickets({
  customer: c,
  tickets,
  canWrite,
}: {
  customer: Customer;
  tickets: Ticket[] | undefined;
  canWrite: boolean;
}) {
  return (
    <Card
      title="What they asked"
      actions={
        canWrite && (
          <Link to="/console/support" search={{ to: c.id }} className={`text-sm ${textLink}`}>
            Write to them
          </Link>
        )
      }
    >
      {tickets?.length === 0 && <p className="text-fg-muted">Nothing yet.</p>}
      {tickets && tickets.length > 0 && (
        <ul aria-label="What they asked" className={list}>
          {tickets.slice(0, 2 * few).map((t) => {
            const state = deskState(t, true);
            return (
              <li key={t.id} className={row}>
                <div className="min-w-0 flex-[1_1_14rem]">
                  <Link
                    to="/console/support/$ticketId"
                    params={{ ticketId: t.id }}
                    className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline"
                  >
                    {t.subject}
                  </Link>
                  <p className="text-fg-muted">
                    {[t.number, t.since && calendarDay(t.since)].filter(Boolean).join(", ")}
                  </p>
                </div>
                <Badge tone={state.tone}>{state.label}</Badge>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

/** All that they asked, the newest first. */
export const useTheirTickets = (customerId: string, enabled: boolean) =>
  useQuery(DeskService.method.listTickets, { customerId }, { enabled, retry: false }).data?.tickets;

/** What their bills say. */
export function ForBills({ customer: c, canChange }: { customer: Customer; canChange: boolean }) {
  const { data, error } = useQuery(BuyerService.method.readBuyer, { customerId: c.id });
  const b = data?.buyer;
  const a = b?.address;
  return (
    <Card
      title="For their bills"
      actions={
        <ToPart customerId={c.id} part="address">
          {canChange ? "Change" : "All of it"}
        </ToPart>
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && !b && <p className="text-fg-muted">Nobody has entered an address yet.</p>}
      {b && (
        <Facts
          facts={[
            [b.firm ? "Firm" : "Person", b.name || "–"],
            ...(a
              ? [
                  [
                    "Address",
                    [
                      ...a.lines,
                      [a.postcode, a.city].filter(Boolean).join(" "),
                      countryName(a.country),
                    ]
                      .filter(Boolean)
                      .join(", "),
                  ] as const,
                ]
              : []),
            ...(b.firm ? [["VAT number", b.taxNumber || "None"] as const] : []),
            ...(b.language ? [["In", languageName(b.language)] as const] : []),
          ]}
        />
      )}
    </Card>
  );
}
