// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BesideBill,
  BesideService,
  type BesideTrouble,
  CustomerService,
  type Look,
  type Ticket,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Eye } from "lucide-react";
import type { ReactNode } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { enterLook, type LookWay } from "../../lib/look.ts";
import { moneyText } from "../../lib/money.ts";
import { useSide } from "../../lib/side.tsx";
import { useAction } from "../domains/useAction.ts";
import { deskState, whoOf } from "./Desk.tsx";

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

export function Beside({
  ticket: t,
  canLook,
  canBill,
  beforeLook,
  onEnter = enterLook,
}: {
  ticket: Ticket;
  /** Whether they may look at the panel as a customer. */
  canLook: boolean;
  /** Whether they may see bills, and what is paid for. */
  canBill: boolean;
  /** What to do before one leaves the page. */
  beforeLook?: () => Promise<void>;
  onEnter?: (look: Look, customerId: string, way: LookWay) => void;
}) {
  const { staff } = useSide();
  const { data, error } = useBeside(t.id);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || (!t.customerId && !data.others.length && !data.projects.length)) return null;
  return (
    <Card title={t.customerId ? t.customerName : whoOf(t)}>
      <div className="flex flex-col gap-5 text-sm">
        {(data.customerSince || (canLook && t.customerId)) && (
          <div className="flex flex-col items-start gap-3">
            {data.customerSince && (
              <p className="text-fg-muted">A customer since {formatTime(data.customerSince)}</p>
            )}
            {canLook && t.customerId && (
              <SeePanel ticket={t} before={beforeLook} onEnter={onEnter} />
            )}
          </div>
        )}
        {data.projects.length > 0 && <Troubles ticketId={t.id} known={data.troubles} />}
        <Part title="Bills that are late" show={data.lateBills.length > 0}>
          {data.lateBills.map((b) => (
            <li key={b.id}>
              <Bill bill={b} customerId={t.customerId} />
            </li>
          ))}
        </Part>
        <Part title="Projects" show={data.projects.length > 0} more={data.moreProjects}>
          {data.projects.map((p) => (
            <li key={p.id} className="flex flex-col gap-1">
              <span className="flex flex-wrap items-center gap-2">
                <Link
                  to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                  params={{ projectId: p.id, section: undefined }}
                  className="break-all underline underline-offset-4"
                >
                  {p.name}
                </Link>
                {p.plan && <span className="break-words text-fg-muted">{p.plan}</span>}
                {p.suspendedAt && <Badge tone="danger">Suspended</Badge>}
              </span>
              {p.suspendedAt && (
                <span className="break-words text-fg-muted">
                  {[`Since ${formatTime(p.suspendedAt)}`, p.suspendedFor]
                    .filter(Boolean)
                    .join(": ")}
                </span>
              )}
            </li>
          ))}
        </Part>
        <Part title="Domains" show={data.domains.length > 0} more={data.moreDomains}>
          {data.domains.map((d) => (
            <li key={d.id} className="break-all">
              {canBill ? (
                <Link
                  to="/panel/domains/$customerId/$domainId"
                  params={{ customerId: t.customerId, domainId: d.id }}
                  className="underline underline-offset-4"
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
        <Part title="Other tickets" show={data.others.length > 0}>
          {data.others.slice(0, shownOthers).map((o) => (
            <li key={o.id} className="flex flex-wrap items-center gap-2">
              <Link
                to="/console/support/$ticketId"
                params={{ ticketId: o.id }}
                className="break-words underline underline-offset-4"
              >
                {o.subject}
              </Link>
              <Badge tone={deskState(o, staff).tone}>{deskState(o, staff).label}</Badge>
            </li>
          ))}
        </Part>
      </div>
    </Card>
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
    <section className="flex flex-col gap-2">
      <h3 className="font-medium">{title}</h3>
      <ul aria-label={title} className="flex flex-col gap-2">
        {children}
      </ul>
      {more > 0 && <p className="text-fg-muted">And {more} more</p>}
    </section>
  );
}

/** What is wrong in their projects, and what was in the last day. Their servers are asked for jobs. */
function Troubles({ ticketId, known }: { ticketId: string; known: BesideTrouble[] }) {
  const { data: jobs, error } = useQuery(
    BesideService.method.readBesideJobs,
    { ticketId },
    { refetchInterval: 300_000 },
  );
  const all = [...known, ...(jobs?.troubles ?? [])];
  return (
    <div className="flex flex-col gap-2">
      <Part title="What went wrong in the last day" show={all.length > 0}>
        {all.map((x) => (
          <li
            key={`${x.projectId} ${x.text} ${x.beganAt?.seconds}`}
            className="flex flex-col gap-0.5"
          >
            <span className={`break-words ${x.endedAt ? "" : "text-danger-fg"}`}>
              {x.project ? `${x.project}: ${x.text}` : x.text}
            </span>
            <span className="text-fg-muted">
              {x.endedAt
                ? `It ended on ${formatTime(x.endedAt)}`
                : `It goes on, since ${formatTime(x.beganAt)}`}
            </span>
          </li>
        ))}
      </Part>
      {all.length === 0 && jobs && jobs.unknown.length === 0 && (
        <p className="text-fg-muted">Nothing has failed in their projects in the last day.</p>
      )}
      {jobs && jobs.unknown.length > 0 && (
        <p className="break-words text-warning-fg">
          The server of {jobs.unknown.join(", ")} does not answer, so nobody knows whether scheduled
          jobs failed there.
        </p>
      )}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
    </div>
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
        className="underline underline-offset-4"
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
        size="sm"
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
        {busy === "" && <Eye aria-hidden size={14} />}
        See their panel
      </Button>
      <p className="text-fg-muted">
        For an hour at most, and you can change nothing. They can read that you looked, for this
        ticket.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}
