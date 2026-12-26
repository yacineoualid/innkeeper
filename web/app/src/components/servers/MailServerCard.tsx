// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type MailListing, MailListState, MailServerService, MailState } from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeLearned, describeListing, describeMailState } from "../../lib/mail.ts";
import { MailQueue } from "./MailQueue.tsx";

/** A server's mail server, for those who look after it (ADR-0037, ADR-0038). */
export function MailServerCard({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    MailServerService.method.getMailServer,
    { nodeId },
    {
      refetchInterval: (query) =>
        query.state.data?.state === MailState.APPLYING || query.state.data?.message
          ? 5_000
          : 30_000,
    },
  );
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();

  async function set(on: boolean) {
    setBusy(true);
    setProblem(undefined);
    try {
      await createClient(MailServerService, transport).setSpamFilter({ nodeId, on });
      await refetch();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const title = "Mail";
  if (isPending) {
    return (
      <Card title={title}>
        <p className="text-fg-muted">Loading…</p>
      </Card>
    );
  }
  if (!data) {
    return (
      <Card title={title}>
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Card>
    );
  }
  // One that has no mail, and is not to have any, need not be read about.
  if (!data.host) return null;
  const none = data.state === MailState.UNSPECIFIED;
  const state = describeMailState(data.state);
  return (
    <Card
      title={title}
      description={
        none
          ? "No project on this server has a domain with mail yet. The mail server comes with the first one."
          : `Others bring mail to ${data.host}, and mail programs connect there.`
      }
      actions={!none && <Badge tone={state.tone}>{state.label}</Badge>}
    >
      <div className="flex flex-col gap-3">
        {data.message && (
          <Notice tone={data.state === MailState.FAILED ? "danger" : "warning"}>
            {data.message}
          </Notice>
        )}
        <h3 className="font-medium">Spam</h3>
        <p>
          {data.looksForSpam
            ? "Everything that comes in is looked at. What is clearly spam is refused, and what looks like it goes into each mailbox's folder Junk."
            : "Nobody looks for spam: everything goes to the inbox."}
        </p>
        {data.looksForSpam && !none && (
          <p className="text-sm text-fg-muted">
            {describeLearned(data.learnedSpam, data.learnedGood, data.learnedEnough)}
          </p>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
        {canManage && (
          <div className="flex flex-wrap items-center gap-3">
            <Button busy={busy} onClick={() => void set(!data.looksForSpam)}>
              {data.looksForSpam ? "Stop looking for spam" : "Look for spam"}
            </Button>
            <span className="text-sm text-fg-muted">It needs about 150 MiB of memory.</span>
          </div>
        )}
        {data.lists.length > 0 && <Listings lists={data.lists} />}
        {data.state === MailState.READY && <MailQueue nodeId={nodeId} canManage={canManage} />}
      </div>
    </Card>
  );
}

/** Whether the server's addresses are on lists of senders of spam (ADR-0038). */
function Listings({ lists }: { lists: MailListing[] }) {
  return (
    <section aria-label="Lists of senders of spam" className="flex flex-col gap-2">
      <h3 className="font-medium">Is the server on a list of senders of spam?</h3>
      <ul className="divide-y divide-line">
        {lists.map((l) => {
          const { label, tone } = describeListing(l.state);
          const bad = l.state === MailListState.LISTED || l.state === MailListState.NO_SENDER;
          return (
            <li
              key={`${l.name} ${l.address}`}
              className="flex flex-wrap items-center justify-between gap-2 py-2"
            >
              <span>
                {l.name} <span className="text-fg-muted">for {l.address}</span>
              </span>
              <span className="flex flex-wrap items-center gap-3">
                {bad && (
                  <a
                    className="font-medium underline underline-offset-4"
                    href={l.link}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Look it up, and have it taken off
                  </a>
                )}
                <Badge tone={tone}>{label}</Badge>
              </span>
            </li>
          );
        })}
      </ul>
      {lists.some((l) => l.state === MailListState.SILENT) && (
        <p className="text-sm text-fg-muted">
          Lists do not answer everybody: many refuse whoever asks by a large public resolver.
        </p>
      )}
    </section>
  );
}
