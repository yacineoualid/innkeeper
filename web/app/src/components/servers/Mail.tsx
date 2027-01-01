// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type MailListing, MailListState, MailServerService, MailState } from "@innkeeper/api";
import { Badge, Card, Notice, Rule, Skeleton, Switch, textLink } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeLearned, describeListing } from "../../lib/mail.ts";
import { MailQueue } from "./MailQueue.tsx";

const useMailServer = (nodeId: string) =>
  useQuery(
    MailServerService.method.getMailServer,
    { nodeId },
    {
      refetchInterval: (query) =>
        query.state.data?.state === MailState.APPLYING || query.state.data?.message
          ? 5_000
          : 30_000,
    },
  );

/** Whether a server takes and sends mail, and looks for spam (ADR-0037, ADR-0038). */
export function MailRules({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, refetch } = useMailServer(nodeId);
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

  if (!data) {
    return (
      <Rule
        name="Mail"
        holds={error ? "It does not say" : <Skeleton className="h-6 w-56 max-w-full" />}
      >
        {error && errorMessage(error)}
      </Rule>
    );
  }
  // One that has no mail, and is not to have any, need not be read about.
  if (!data.host) return null;
  const none = data.state === MailState.UNSPECIFIED;
  return (
    <>
      <Rule
        name="Mail"
        holds={
          none
            ? "No project here has mail yet"
            : data.state === MailState.FAILED
              ? "The mail server could not be set up"
              : data.state === MailState.APPLYING
                ? "The mail server gets ready"
                : `Others bring mail to ${data.host}`
        }
      >
        <div className="flex flex-col gap-3">
          <p>
            {none
              ? "The mail server comes with the first domain that has mail."
              : "Mail programs connect there, too."}
          </p>
          {data.message && (
            <Notice tone={data.state === MailState.FAILED ? "danger" : "warning"}>
              {data.message}
            </Notice>
          )}
        </div>
      </Rule>
      <Rule
        name="Spam"
        holds={data.looksForSpam ? "All that comes in is looked at" : "Nobody looks for spam"}
        action={
          <Switch
            label="Look for spam"
            hideLabel
            checked={data.looksForSpam}
            disabled={!canManage || busy}
            onChange={(on) => void set(on)}
          />
        }
      >
        <div className="flex flex-col gap-3">
          <p>
            {data.looksForSpam
              ? "What is clearly spam is refused, and what looks like it goes into each mailbox's folder Junk."
              : "Everything goes to the inbox. Looking for it needs about 150 MiB of memory."}
            {data.looksForSpam &&
              !none &&
              ` ${describeLearned(data.learnedSpam, data.learnedGood, data.learnedEnough)}`}
          </p>
          {problem && <Notice tone="danger">{problem}</Notice>}
        </div>
      </Rule>
    </>
  );
}

/** What a server with mail has to say besides: what waits, and whether others trust it. */
export function MailNow({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const { data } = useMailServer(nodeId);
  if (!data?.host) return null;
  return (
    <>
      {data.state === MailState.READY && <MailQueue nodeId={nodeId} canManage={canManage} />}
      {data.lists.length > 0 && <Listings lists={data.lists} />}
    </>
  );
}

/** Whether the server's addresses are on lists of senders of spam (ADR-0038). */
function Listings({ lists }: { lists: MailListing[] }) {
  return (
    <Card
      title="Is it on a list of senders of spam?"
      description="Many providers ask these before they take mail from a server."
    >
      <ul aria-label="Lists of senders of spam" className="divide-y divide-line text-sm">
        {lists.map((l) => {
          const { label, tone } = describeListing(l.state);
          const bad = l.state === MailListState.LISTED || l.state === MailListState.NO_SENDER;
          return (
            <li
              key={`${l.name} ${l.address}`}
              className="flex flex-wrap items-center justify-between gap-2 py-2.5"
            >
              <span>
                <span className="font-medium">{l.name}</span>{" "}
                <span className="text-fg-muted">for {l.address}</span>
              </span>{" "}
              <span className="flex flex-wrap items-center gap-3">
                {bad && (
                  <a className={textLink} href={l.link} target="_blank" rel="noreferrer">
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
    </Card>
  );
}
