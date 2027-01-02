// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type Report,
  type ReportedProject,
  ReportKind,
  ReportOutcome,
  ReportService,
} from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Notice, SegmentedControl } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Flag } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { reportWords } from "../../lib/reportWords.ts";
import { Decide } from "./Decide.tsx";

export const kindLabel = (k: ReportKind) =>
  k === ReportKind.UNSPECIFIED ? "Report" : reportWords.en.kinds[k].label;

const pressing = (k: ReportKind) =>
  k === ReportKind.CHILD_ABUSE || k === ReportKind.FALSE_PAGE || k === ReportKind.HARMFUL_FILES;

const outcomeText: Record<ReportOutcome, string> = {
  [ReportOutcome.UNSPECIFIED]: "",
  [ReportOutcome.SUSPENDED]: "Suspended",
  [ReportOutcome.DEALT_WITH]: "Dealt with otherwise",
  [ReportOutcome.NOTHING]: "Nothing to do",
};

/** What was reported of what is hosted here, for the staff to decide about (ADR-0052). */
export function Reports() {
  const [decided, setDecided] = useState<"waiting" | "decided">("waiting");
  const { data, error, refetch } = useQuery(
    ReportService.method.listReports,
    { decided: decided === "decided" },
    { refetchInterval: 30_000 },
  );
  const reports = data?.reports ?? [];
  return (
    <Card
      title="Reports"
      description="Look at each soon: the law in the EU wants a decision without delay."
      actions={
        <SegmentedControl
          legend="Which reports"
          hideLegend
          name="reports"
          value={decided}
          onChange={setDecided}
          options={[
            { value: "waiting", label: data ? `Waiting (${data.waiting})` : "Waiting" },
            { value: "decided", label: "Decided" },
          ]}
        />
      }
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && !data.emails && (
          <Notice tone="warning">
            There is no relay for emails in{" "}
            <Link to="/console/settings" hash="email" className="underline underline-offset-4">
              Settings
            </Link>
            , so nobody hears of a report or of a decision. The law in the EU wants that whoever
            sent one does.
          </Notice>
        )}
        {data && reports.length === 0 && (
          <EmptyState
            icon={<Flag size={28} />}
            title={decided === "waiting" ? "Nothing waits for you" : "None in the last 90 days"}
          >
            What somebody reports on the page for it shows here.
          </EmptyState>
        )}
        {reports.length > 0 && (
          <ul
            aria-label={decided === "waiting" ? "Reports that wait" : "Reports with a decision"}
            className="divide-y divide-line"
          >
            {reports.map((r) => (
              <ReportItem key={r.id} report={r} onDone={refetch} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function ReportItem({ report: r, onDone }: { report: Report; onDone: () => Promise<unknown> }) {
  const [asked, setAsked] = useState<ReportOutcome>(ReportOutcome.UNSPECIFIED);
  const waits = r.outcome === ReportOutcome.UNSPECIFIED;
  const stands = r.projects.length > 0 && r.projects.every((p) => p.suspended || !p.id);
  return (
    <li className="flex flex-col gap-3 py-5 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="font-medium">{r.number}</h2>
        <Badge tone={pressing(r.kind) ? "danger" : "neutral"}>{kindLabel(r.kind)}</Badge>
        {!waits && (
          <Badge tone={r.outcome === ReportOutcome.NOTHING ? "neutral" : "success"}>
            {outcomeText[r.outcome]}
          </Badge>
        )}
        <span className="text-fg-muted">{formatTime(r.receivedAt)}</span>
      </div>
      {waits && r.kind === ReportKind.CHILD_ABUSE && (
        <Notice tone="danger" title="Do not copy or send around what is there">
          Having it is a crime in many countries, also for you. Suspend the project, leave its files
          as they are, and tell the police at once. In the USA, the law wants you to tell the{" "}
          <a
            href="https://report.cybertip.org/"
            rel="noreferrer"
            className="underline underline-offset-4"
          >
            CyberTipline
          </a>
          .
        </Notice>
      )}
      <dl className="flex flex-col gap-3">
        <Row label="Where">
          {/* No links: a click would open what may do harm. */}
          <ul className="flex flex-col gap-0.5 font-mono text-xs">
            {r.addresses.map((a) => (
              <li key={a} className="break-all">
                {a}
                {r.notHere.includes(a) && (
                  <span className="font-sans text-fg-muted"> (nobody’s here)</span>
                )}
              </li>
            ))}
          </ul>
        </Row>
        <Row label="What is wrong">
          <p className="whitespace-pre-line break-words">{r.why}</p>
        </Row>
        <Row label="Whose it is">
          {r.projects.length === 0 ? (
            <p>
              No project here had this address when the report came in. For an IP address, look
              which project sends or connects much.
            </p>
          ) : (
            <ul className="flex flex-col gap-2">
              {r.projects.map((p) => (
                <Whose key={p.id || p.name} project={p} />
              ))}
            </ul>
          )}
        </Row>
        <Row label="Sent by">
          <p className="break-words">
            {[r.name, r.email].filter(Boolean).join(", ") || "Somebody who did not say their name"}
          </p>
        </Row>
        {r.copyright && (
          <Row label="For copyright in the USA">
            <p className="whitespace-pre-line break-words">
              {`${r.copyright.work}\n${r.copyright.address}\n${r.copyright.phone}\nSigned: ${r.copyright.signature}`}
            </p>
          </Row>
        )}
        {!waits && (
          <Row label="Decided">
            <p>
              {formatTime(r.decidedAt)}
              {r.decidedBy && `, by ${r.decidedBy}`}
            </p>
            {r.note && <p className="mt-1 whitespace-pre-line break-words">{r.note}</p>}
          </Row>
        )}
      </dl>
      {waits && asked === ReportOutcome.UNSPECIFIED && (
        <div className="flex flex-wrap gap-2">
          {r.projects.some((p) => p.id) && (
            <Button
              variant="danger"
              aria-label={`${stands ? "It is suspended…" : "Suspend…"} (${r.number})`}
              onClick={() => setAsked(ReportOutcome.SUSPENDED)}
            >
              {stands ? "It is suspended…" : "Suspend…"}
            </Button>
          )}
          <Button
            aria-label={`Dealt with otherwise… (${r.number})`}
            onClick={() => setAsked(ReportOutcome.DEALT_WITH)}
          >
            Dealt with otherwise…
          </Button>
          <Button
            aria-label={`Nothing to do… (${r.number})`}
            onClick={() => setAsked(ReportOutcome.NOTHING)}
          >
            Nothing to do…
          </Button>
        </div>
      )}
      {waits && asked !== ReportOutcome.UNSPECIFIED && (
        <Decide
          report={r}
          outcome={asked}
          onCancel={() => setAsked(ReportOutcome.UNSPECIFIED)}
          onDone={onDone}
        />
      )}
    </li>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs text-fg-muted">{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

/** A project that has the address, with what speaks for or against its customer. */
function Whose({ project: p }: { project: ReportedProject }) {
  const isNew =
    p.customerNewUntil && Number(p.customerNewUntil.seconds) * 1000 > Date.now() ? true : undefined;
  return (
    <li className="flex flex-wrap items-center gap-2">
      <span>
        {p.id ? (
          <Link
            to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
            params={{ projectId: p.id }}
            className="font-medium underline underline-offset-4"
          >
            {p.name}
          </Link>
        ) : (
          <span className="font-medium">{p.name}, which is removed</span>
        )}
        {p.customerId ? (
          <>
            {" of "}
            <Link
              to="/console/customers/$customerId"
              params={{ customerId: p.customerId }}
              className="underline underline-offset-4"
            >
              {p.customerName}
            </Link>
          </>
        ) : (
          ", your own"
        )}
      </span>
      {isNew && <Badge tone="warning">New customer</Badge>}
      {p.suspended && <Badge tone="danger">Suspended</Badge>}
      {p.otherReports > 0 && (
        <span className="text-fg-muted">
          {p.otherReports === 1 ? "One other report" : `${p.otherReports} other reports`}
          {p.ledToSuspension > 0 && `, of which ${p.ledToSuspension} ended with a suspension`}
        </span>
      )}
    </li>
  );
}
