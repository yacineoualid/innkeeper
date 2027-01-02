// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BesideBill,
  BesideService,
  CustomerService,
  type Look,
  type Ticket,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Door,
  Notice,
  Thing,
  Things,
  textLink,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Eye } from "lucide-react";
import type { ReactNode } from "react";
import { sinceWhen } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { dayIn, formatDate } from "../../lib/format.ts";
import { enterLook, type LookWay } from "../../lib/look.ts";
import { moneyText } from "../../lib/money.ts";
import { projectPath } from "../../lib/projects.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { deskState, whoOf } from "../../lib/tickets.ts";
import { CustomerNote } from "../customers/CustomerNote.tsx";
import { useAction } from "../domains/useAction.ts";

/** How many of the other tickets are shown. The rest is there to be joined. */
const shownOthers = 5;

/** What Innkeeper knows about whoever asks, beside their ticket (ADR-0054, decision 28). */
export function useBeside(ticketId: string) {
  return useQuery(
    BesideService.method.readBeside,
    { ticketId },
    { refetchInterval: 60_000, enabled: ticketId !== "" },
  );
}

/** Who asks, the note about them, and what they asked before. What is wrong with what they have is above the answer. */
export function Beside({
  ticket: t,
  beforeLook,
  onEnter = enterLook,
}: {
  ticket: Ticket;
  /** What to do before one leaves the page. */
  beforeLook?: () => Promise<void>;
  onEnter?: (look: Look, customerId: string, way: LookWay) => void;
}) {
  const { staff, can } = useSide();
  const { data, error } = useBeside(t.id);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  const customer = t.customerId;
  return (
    <>
      <section
        aria-label="Who it is"
        className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5 text-sm"
      >
        <div className="flex items-center gap-3">
          <Door name={t.customerName || whoOf(t)} />
          <div className="min-w-0">
            <p className="text-base font-semibold [overflow-wrap:anywhere]">
              {customer ? (
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: customer }}
                  className="underline-offset-4 hover:underline"
                >
                  {t.customerName}
                </Link>
              ) : (
                whoOf(t)
              )}
            </p>
            {data.customerSince && (
              <p className="text-fg-muted">Customer since {lower(sinceWhen(data.customerSince))}</p>
            )}
          </div>
        </div>
        {!t.projectId && t.about && (
          <Part title="About" show>
            <li className="[overflow-wrap:anywhere]">{t.about}</li>
          </Part>
        )}
        <Part title="Projects" show={data.projects.length > 0} more={data.moreProjects}>
          {data.projects.map((p) => (
            <li key={p.id} className="flex flex-col gap-1">
              <span className="flex flex-wrap items-center gap-2">
                <Link
                  to={projectPath}
                  params={{ projectId: p.id, section: undefined }}
                  className={textLink}
                >
                  {p.name}
                </Link>
                {p.plan && <span className="[overflow-wrap:anywhere] text-fg-muted">{p.plan}</span>}
                {p.suspendedAt && <Badge tone="danger">Suspended</Badge>}
              </span>
              {p.suspendedAt && (
                <span className="[overflow-wrap:anywhere] text-fg-muted">
                  {[`Since ${dayIn(timestampDate(p.suspendedAt))}`, p.suspendedFor]
                    .filter(Boolean)
                    .join(": ")}
                </span>
              )}
            </li>
          ))}
        </Part>
        <Part title="Domains" show={data.domains.length > 0} more={data.moreDomains}>
          {data.domains.map((d) => (
            <li key={d.id} className="[overflow-wrap:anywhere]">
              {can(Permission.BillingRead) ? (
                <Link
                  to="/panel/domains/$customerId/$domainId"
                  params={{ customerId: customer, domainId: d.id }}
                  className={textLink}
                >
                  {d.name}
                </Link>
              ) : (
                d.name
              )}
              {d.expiresAt && (
                <span className="text-fg-muted"> until {formatDate(d.expiresAt)}</span>
              )}
            </li>
          ))}
        </Part>
        <Part title="Bills that are late" show={data.lateBills.length > 0}>
          {data.lateBills.map((b) => (
            <li key={b.id}>
              <Bill bill={b} customerId={customer} />
            </li>
          ))}
        </Part>
        {customer && can(Permission.CustomersRead) && (
          <div className="flex flex-col items-start gap-2">
            <SeePanel ticket={t} before={beforeLook} onEnter={onEnter} />
          </div>
        )}
      </section>
      {customer && <CustomerNote customerId={customer} />}
      {data.others.length > 0 && (
        <Card title="Before this">
          <ul aria-label="Before this" className="divide-y divide-line">
            {data.others.slice(0, shownOthers).map((o) => (
              <li key={o.id} className="flex flex-col gap-0.5 py-2.5 first:pt-0 last:pb-0">
                <Link
                  to="/console/support/$ticketId"
                  params={{ ticketId: o.id }}
                  className={`w-fit ${textLink} [overflow-wrap:anywhere]`}
                >
                  {o.subject}
                </Link>
                <span className="text-fg-muted">
                  {deskState(o, staff).label}
                  {o.since && `, ${dayIn(timestampDate(o.since))}`}
                </span>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </>
  );
}

const lower = (s: string) => s.replace(/^(Today|Yesterday)$/, (d) => d.toLowerCase());

/** The same in a line, where there is no room beside the conversation: the rest is below it. */
export function WhoInShort({ ticket: t }: { ticket: Ticket }) {
  const { can } = useSide();
  const { data } = useBeside(t.id);
  const note = useQuery(
    CustomerService.method.readCustomerNote,
    { customerId: t.customerId },
    { enabled: t.customerId !== "" && can(Permission.SupportRead), retry: false },
  ).data?.note?.text;
  if (!t.customerId || !data) return null;
  const plans = [...new Set(data.projects.map((p) => p.plan).filter(Boolean))].join(" and ");
  return (
    <Things label="Who asks">
      <Thing
        icon={<Door name={t.customerName} quiet />}
        title={
          <Link
            to="/console/customers/$customerId"
            params={{ customerId: t.customerId }}
            className={thingLink}
          >
            {t.customerName}
          </Link>
        }
        opens
      >
        {[plans, data.lateBills.length > 0 && "A bill is late", note].filter(Boolean).join(". ")}
      </Thing>
    </Things>
  );
}

function Part({
  title,
  show,
  more = 0,
  children,
}: {
  title: string;
  show: boolean;
  more?: number;
  children: ReactNode;
}) {
  if (!show) return null;
  return (
    <section className="flex flex-col gap-1.5">
      <h3 className="text-fg-muted">{title}</h3>
      <ul aria-label={title} className="flex flex-col gap-1.5">
        {children}
      </ul>
      {more > 0 && <p className="text-fg-muted">And {more} more</p>}
    </section>
  );
}

function Bill({ bill: b, customerId }: { bill: BesideBill; customerId: string }) {
  const due = b.dueOn ? `was to be paid by ${formatDate(b.dueOn)}` : "";
  if (!b.owed) return `${b.number} ${due}`;
  return (
    <>
      <Link
        to="/console/bills/$customerId/$invoiceId"
        params={{ customerId, invoiceId: b.id }}
        className={textLink}
      >
        {b.number}
      </Link>
      , {moneyText(b.owed)}, {due}
    </>
  );
}

/** Goes to the panel as the customer sees it, with the ticket as the reason. */
function SeePanel({
  ticket: t,
  before,
  onEnter,
}: {
  ticket: Ticket;
  before?: () => Promise<void>;
  onEnter: (look: Look, customerId: string, way: LookWay) => void;
}) {
  const customers = createClient(CustomerService, useTransport());
  const { busy, error, run } = useAction(async () => undefined);
  return (
    <>
      <Button
        busy={busy !== ""}
        onClick={() =>
          void run("look", async () => {
            const { look } = await customers.beginLook({
              customerId: t.customerId,
              reason: `Your ticket ${t.number}`,
            });
            if (!look) return;
            await before?.();
            onEnter(look, t.customerId, {
              to: t.projectId ? `/panel/projects/${t.projectId}` : "/panel",
              back: `/console/support/${t.id}`,
            });
          })
        }
      >
        {busy === "" && <Eye aria-hidden size={16} />}
        See what they see
      </Button>
      <p className="text-fg-muted">They can read that you looked, for this ticket.</p>
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}
