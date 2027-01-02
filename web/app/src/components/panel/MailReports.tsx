// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  FakesAdvice,
  type GetMailReportsResponse,
  type MailDomain,
  MailService,
  type MailSource,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { describeProof } from "../../lib/mail.ts";

/**
 * Who sends in a domain's name, as other providers report it, and whether they are asked
 * to refuse fakes (ADR-0038, decision 18).
 */
export function MailReports({
  domain: d,
  canManage,
  onChange,
}: {
  domain: MailDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    MailService.method.getMailReports,
    { domainId: d.id },
    { refetchOnWindowFocus: false, retry: false },
  );
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();

  async function set(refuse: boolean) {
    setBusy(true);
    setProblem(undefined);
    try {
      await createClient(MailService, transport).setMailFakes({ domainId: d.id, refuse });
      await Promise.all([refetch(), onChange()]);
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card
      title={`Who sends in the name of ${d.name}`}
      description="Anybody can write any sender. Large providers report each day which servers did so, and which could prove that they may. These are the last 30 days."
    >
      <div className="flex flex-col gap-4">
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && (
          <>
            <Advice
              reports={data}
              domain={d.name}
              busy={busy}
              onSet={canManage ? (refuse) => void set(refuse) : undefined}
            />
            {problem && <Notice tone="danger">{problem}</Notice>}
            {data.record && !data.reportsHere && (
              <Notice tone="warning">
                The record <code>_dmarc.{d.name}</code> is another one, and has no reports sent
                here: <code className="break-all">{data.record}</code>. Add{" "}
                <code className="break-all">rua=mailto:mail-reports@{d.name}</code> to it.
              </Notice>
            )}
            {data.sources.length > 0 && (
              <ul aria-label="Servers that sent" className="divide-y divide-line">
                {data.sources.map((s) => (
                  <Source key={s.address} source={s} />
                ))}
              </ul>
            )}
            {data.connections > 0n && <Encryption reports={data} />}
            {data.since && data.until && (
              <p className="text-sm text-fg-muted">
                From {formatDate(data.since)} to {formatDate(data.until)}, as reported by{" "}
                {data.reporters.join(", ")}.
              </p>
            )}
          </>
        )}
      </div>
    </Card>
  );
}

function Advice({
  reports: r,
  domain,
  busy,
  onSet,
}: {
  reports: GetMailReportsResponse;
  domain: string;
  busy: boolean;
  onSet?: (refuse: boolean) => void;
}) {
  const refuse = (label: string, variant?: "primary" | "ghost") =>
    onSet && (
      <Button variant={variant} busy={busy} onClick={() => onSet(true)}>
        {label}
      </Button>
    );
  const allow = onSet && (
    <Button variant="ghost" busy={busy} onClick={() => onSet(false)}>
      Do not ask them any more
    </Button>
  );
  const early = refuse("Have others refuse fakes already now", "ghost");
  switch (r.advice) {
    case FakesAdvice.NO_FILTER:
      return (
        <Said text="Reports are read only while the server looks for spam. Without that, nobody can tell a true report from a fake one.">
          {early}
        </Said>
      );
    case FakesAdvice.WAIT:
      return (
        <Said text="Wait until there are two weeks of reports with messages from here. Then one sees who sends for you, and can have others refuse everybody else.">
          {early}
        </Said>
      );
    case FakesAdvice.OWN_FAIL:
      return (
        <Notice
          tone="warning"
          title="Some of your own messages could not prove where they are from"
        >
          <div className="flex flex-col items-start gap-3">
            <p>
              Look at the records of the domain: the ones for sending and for your signature have to
              be found.
              {r.refuseFakes && " Until then, others refuse some of your mail."}
            </p>
            {r.refuseFakes && allow}
          </div>
        </Notice>
      );
    case FakesAdvice.READY:
      return (
        <Notice tone="info" title="You can have others refuse fakes now">
          <div className="flex flex-col items-start gap-3">
            <p>
              What your server sent could prove that it is from you. Look at the other servers
              below: is one of them a service of yours, such as one for newsletters? Set it up with
              its records first, or its mail is refused, too.
            </p>
            {refuse("Have others refuse fakes", "primary")}
          </div>
        </Notice>
      );
    case FakesAdvice.DONE:
      return (
        <Said
          text={`Others are asked to refuse messages that only claim to be from ${domain}.`}
          tone="success"
        >
          {allow}
        </Said>
      );
    default:
      return (
        <Said text="There are no reports yet. Google, Yahoo, Microsoft and others send one a day once they get mail from you.">
          {early}
        </Said>
      );
  }
}

function Said({
  text,
  tone = "info",
  children,
}: {
  text: string;
  tone?: "info" | "success";
  children?: ReactNode;
}) {
  return (
    <Notice tone={tone}>
      <div className="flex flex-col items-start gap-2">
        <p>{text}</p>
        {children}
      </div>
    </Notice>
  );
}

function Source({ source: s }: { source: MailSource }) {
  const proof = describeProof(s);
  return (
    <li className="flex flex-wrap items-center justify-between gap-2 py-3">
      <div className="min-w-0">
        <p className="flex flex-wrap items-center gap-2 break-all">
          <span>{s.own ? "Your server" : s.name || s.address}</span>
          <Badge tone={proof.tone}>{proof.label}</Badge>
        </p>
        <p className="text-sm text-fg-muted break-all">
          {s.own || s.name ? s.address : "It has no name in the DNS"}
          {s.refused > 0n && `, ${s.refused.toLocaleString("en")} refused or put into Junk`}
        </p>
      </div>
      <p className="tabular-nums">
        {s.messages.toLocaleString("en")} {s.messages === 1n ? "message" : "messages"}
      </p>
    </li>
  );
}

/** Whether others could bring mail with encryption, as they report it. */
function Encryption({ reports: r }: { reports: GetMailReportsResponse }) {
  const all = r.connections.toLocaleString("en");
  if (r.connectionsFailed === 0n) {
    return <p className="text-sm">All {all} connections that brought mail here were encrypted.</p>;
  }
  return (
    <Notice tone="warning">
      Of {all} connections that brought mail here, {r.connectionsFailed.toLocaleString("en")} could
      not be encrypted as others want it: {r.failures.join("; ") || "they do not say why"}.
    </Notice>
  );
}
