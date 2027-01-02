// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useInfiniteQuery, useTransport } from "@connectrpc/connect-query";
import { type AuditEvent, AuditService, type VerifyLogResponse } from "@innkeeper/api";
import { Button, Notice, PageHead, Skeleton } from "@innkeeper/ui";
import { ShieldCheck } from "lucide-react";
import { type ReactNode, useState } from "react";
import { describeAction } from "../../lib/audit.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

const pageSize = 50;

/** The audit log, newest first, with a check of its hash chain. */
export function AuditLog({ children }: { children?: ReactNode }) {
  const [checked, setChecked] = useState<Checked>();
  const { data, error, isPending, fetchNextPage, hasNextPage, isFetchingNextPage } =
    useInfiniteQuery(
      AuditService.method.listEvents,
      { pageSize, beforeId: 0n },
      {
        pageParamKey: "beforeId",
        getNextPageParam: (last) => (last.nextBeforeId === 0n ? undefined : last.nextBeforeId),
      },
    );
  const events = data?.pages.flatMap((p) => p.events) ?? [];

  return (
    <div className="flex flex-col gap-5">
      <PageHead title="What happened" actions={<CheckIt onResult={setChecked} />}>
        Everything that changed something here, and who did it. Nobody can change or delete an entry
        without breaking the chain.
      </PageHead>
      {checked?.error && <Notice tone="danger">{checked.error}</Notice>}
      {checked?.result?.intact && (
        <Notice tone="success">
          All {checked.result.eventsChecked.toLocaleString("en")} entries are as they were written.
        </Notice>
      )}
      {checked?.result && !checked.result.intact && (
        <Notice tone="danger">
          The log is broken at entry {checked.result.firstBrokenId.toString()}:{" "}
          {checked.result.reason}. The {checked.result.eventsChecked.toLocaleString("en")} before it
          are as they were written.
        </Notice>
      )}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <Skeleton className="h-64" />}
      {data && events.length === 0 && <p className="text-fg-muted">Nothing has happened yet.</p>}
      {events.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
          <table className="w-full">
            <caption className="sr-only">What happened</caption>
            <thead className="text-fg-muted">
              <tr>
                {["When", "Who", "What", "About"].map((h) => (
                  <th key={h} scope="col" className="py-2.5 pe-5 text-start font-medium last:pe-0">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-line border-t border-line">
              {events.map((e) => (
                <EventRow key={e.id.toString()} event={e} />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {hasNextPage && (
        <div>
          <Button busy={isFetchingNextPage} onClick={() => void fetchNextPage()}>
            Show older ones
          </Button>
        </div>
      )}
      {children}
    </div>
  );
}

function EventRow({ event }: { event: AuditEvent }) {
  const who =
    event.actorName ||
    event.actorEmail ||
    (event.actorUserId ? `Deleted user ${event.actorUserId.slice(0, 8)}` : "System");
  const details = Object.entries(event.details).sort(([a], [b]) => a.localeCompare(b));
  return (
    <tr className="align-top">
      <td className="py-2 pe-5 whitespace-nowrap text-fg-muted">{formatTime(event.occurredAt)}</td>
      <td className="py-2 pe-5">
        <p>{who}</p>
        {event.actorIsProgram && <p className="text-xs text-fg-muted">A program</p>}
        {event.actorIp && <p className="font-mono text-xs text-fg-muted">{event.actorIp}</p>}
      </td>
      <td className="py-2 pe-5">
        <p className="font-medium">{describeAction(event.action)}</p>
        <p className="font-mono text-xs text-fg-muted">{event.action}</p>
      </td>
      <td className="py-2 font-mono text-xs text-fg-muted">
        {event.targetType && (
          <p>
            {event.targetType} {event.targetId}
          </p>
        )}
        {event.reseller && (
          <p className="font-sans">
            About the sales of {event.reseller}, which are not yours to see.
          </p>
        )}
        {details.map(([k, v]) => (
          <p key={k}>
            {k}: {v}
          </p>
        ))}
      </td>
    </tr>
  );
}

interface Checked {
  result?: VerifyLogResponse;
  error?: string;
}

/** Each entry holds a fingerprint of the one before it, so one that was changed or deleted breaks the chain. */
function CheckIt({ onResult }: { onResult: (c: Checked | undefined) => void }) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  async function check() {
    setBusy(true);
    onResult(undefined);
    try {
      onResult({ result: await createClient(AuditService, transport).verifyLog({}) });
    } catch (e) {
      onResult({ error: errorMessage(e) });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Button busy={busy} onClick={() => void check()}>
      {!busy && <ShieldCheck aria-hidden size={16} />}
      Check the log
    </Button>
  );
}
