// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { MailServerService, type QueuedMessage } from "@innkeeper/api";
import { Badge, Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";

/** What a server still has to bring to others (ADR-0038, decision 16). */
export function MailQueue({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, isFetching, refetch } = useQuery(
    MailServerService.method.listMailQueue,
    { nodeId },
    { refetchOnWindowFocus: false, retry: false },
  );
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();

  async function change(ids: string[], what: "tryNow" | "delete") {
    setBusy(`${what} ${ids.length === 1 ? ids[0] : "all"}`);
    setProblem(undefined);
    try {
      await createClient(MailServerService, transport).changeMailQueue({
        nodeId,
        ids,
        [what]: true,
      });
      await refetch();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy("");
    }
  }

  const list = data?.messages ?? [];
  const loose = list.filter((m) => !m.held).map((m) => m.id);
  return (
    <section aria-label="Waiting messages" className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h3 className="font-medium">Waiting</h3>
        <div className="flex flex-wrap gap-2">
          {canManage && loose.length > 1 && (
            <Button busy={busy === "tryNow all"} onClick={() => void change(loose, "tryNow")}>
              Try all now
            </Button>
          )}
          <Button busy={isFetching && !busy} onClick={() => void refetch()}>
            Look again
          </Button>
        </div>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {problem && <Notice tone="danger">{problem}</Notice>}
      {data && list.length === 0 && (
        <p className="text-fg-muted">Nothing waits: all messages are with whom they are for.</p>
      )}
      {list.length > 0 && (
        <ul aria-label="Messages that wait" className="divide-y divide-line">
          {list.map((m) => (
            <Item
              key={m.id}
              message={m}
              canManage={canManage}
              busy={busy}
              onChange={(what) => void change([m.id], what)}
            />
          ))}
        </ul>
      )}
      {data && data.count > list.length && (
        <p className="text-sm text-fg-muted">
          These are the oldest {list.length} of {data.count.toLocaleString("en")}.
        </p>
      )}
    </section>
  );
}

function Item({
  message: m,
  canManage,
  busy,
  onChange,
}: {
  message: QueuedMessage;
  canManage: boolean;
  busy: string;
  onChange: (what: "tryNow" | "delete") => void;
}) {
  const name = `from ${m.from || "the server"} to ${m.to[0] ?? "nobody"}`;
  return (
    <li className="flex flex-wrap items-start justify-between gap-3 py-3">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <p className="break-all">
          {m.from || "A report of failure"} <span aria-hidden>→</span>
          <span className="sr-only">to</span> {m.to.join(", ")}
          {m.held && (
            <>
              {" "}
              <Badge tone="warning">Held back</Badge>
            </>
          )}
        </p>
        <p className="text-sm text-fg-muted wrap-anywhere">
          Since {formatTime(m.at)}, {formatBytes(m.sizeBytes)}
          {m.why ? `: ${m.why}` : ""}
        </p>
      </div>
      {canManage && (
        <div className="flex gap-2">
          {!m.held && (
            <Button
              aria-label={`Try the message ${name} now`}
              busy={busy === `tryNow ${m.id}`}
              onClick={() => onChange("tryNow")}
            >
              Try now
            </Button>
          )}
          <Button
            variant="ghost"
            aria-label={`Delete the message ${name}`}
            busy={busy === `delete ${m.id}`}
            onClick={() => onChange("delete")}
          >
            Delete
          </Button>
        </div>
      )}
    </li>
  );
}
