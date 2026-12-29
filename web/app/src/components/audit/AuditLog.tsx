// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useInfiniteQuery, useTransport } from "@connectrpc/connect-query";
import { type AuditEvent, AuditService, type VerifyLogResponse } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { ShieldCheck } from "lucide-react";
import { useState } from "react";
import { describeAction } from "../../lib/audit.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

const pageSize = 50;

/** The audit log, newest first, with a check of its hash chain. */
export function AuditLog() {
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
    <div className="flex flex-col gap-6">
      <IntegrityCheck />
      <Card title="Events">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && events.length === 0 && <p className="text-fg-muted">No events yet.</p>}
        {events.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-start text-sm">
              <thead className="text-xs text-fg-muted">
                <tr>
                  <th scope="col" className="py-2 pe-4 font-medium">
                    When
                  </th>
                  <th scope="col" className="py-2 pe-4 font-medium">
                    Who
                  </th>
                  <th scope="col" className="py-2 pe-4 font-medium">
                    What
                  </th>
                  <th scope="col" className="py-2 font-medium">
                    Details
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {events.map((e) => (
                  <EventRow key={e.id.toString()} event={e} />
                ))}
              </tbody>
            </table>
          </div>
        )}
        {hasNextPage && (
          <div className="mt-4">
            <Button busy={isFetchingNextPage} onClick={() => void fetchNextPage()}>
              Load older events
            </Button>
          </div>
        )}
      </Card>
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
      <td className="whitespace-nowrap py-2 pe-4 text-fg-muted">{formatTime(event.occurredAt)}</td>
      <td className="py-2 pe-4">
        <p>{who}</p>
        {event.actorIsProgram && <p className="text-xs text-fg-muted">A program</p>}
        {event.actorIp && <p className="font-mono text-xs text-fg-muted">{event.actorIp}</p>}
      </td>
      <td className="py-2 pe-4">
        <p>{describeAction(event.action)}</p>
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

function IntegrityCheck() {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<VerifyLogResponse>();
  const [error, setError] = useState<string>();

  async function check() {
    setBusy(true);
    setError(undefined);
    try {
      setResult(await createClient(AuditService, transport).verifyLog({}));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Integrity">
      <div className="flex flex-col gap-3">
        <p className="text-fg-muted">
          Each event holds a fingerprint of the one before it, so a changed or deleted event breaks
          the chain. Checking reads the whole log.
        </p>
        <div>
          <Button busy={busy} onClick={() => void check()}>
            {!busy && <ShieldCheck aria-hidden size={14} />}
            Check the log
          </Button>
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
        {result?.intact && (
          <Notice tone="info">All {result.eventsChecked.toString()} events are intact.</Notice>
        )}
        {result && !result.intact && (
          <Notice tone="danger">
            The log is broken at event {result.firstBrokenId.toString()}: {result.reason}. Events
            before it ({result.eventsChecked.toString()}) are intact.
          </Notice>
        )}
      </div>
    </Card>
  );
}
