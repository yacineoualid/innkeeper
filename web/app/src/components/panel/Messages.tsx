// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MailService, type Message } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeMessage } from "../../lib/mail.ts";

/**
 * What became of the messages from and to a project's domains (ADR-0038). The server
 * reads that from its logs when somebody asks.
 */
export function Messages({ projectId }: { projectId: string }) {
  const [search, setSearch] = useState("");
  const [days, setDays] = useState(1);
  // What was asked for; nothing until somebody does.
  const [asked, setAsked] = useState<{ search: string; days: number }>();
  const { data, error, isFetching, refetch } = useQuery(
    MailService.method.listMessages,
    { projectId, search: asked?.search ?? "", days: asked?.days ?? 1 },
    { enabled: asked !== undefined, refetchOnWindowFocus: false, retry: false },
  );

  function look(e: FormEvent) {
    e.preventDefault();
    const next = { search: search.trim(), days };
    if (asked && asked.search === next.search && asked.days === next.days) void refetch();
    else setAsked(next);
  }

  return (
    <Card
      title="What became of a message"
      description="Whether it arrived, waits or was refused, and in which words. It is read from the server's logs."
    >
      <div className="flex flex-col gap-4">
        <form onSubmit={look} className="flex flex-wrap items-end gap-3">
          <div className="min-w-56 flex-1">
            <Field
              label="Address"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              hint="All of it or a part, of the sender or the recipient. Empty for all."
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          <SelectField
            label="How far back"
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            <option value={1}>One day</option>
            <option value={3}>3 days</option>
            <option value={7}>7 days</option>
          </SelectField>
          <Button type="submit" busy={isFetching}>
            Look
          </Button>
        </form>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && !error && data.messages.length === 0 && (
          <p className="text-fg-muted">There are no such messages in this time.</p>
        )}
        {data && !error && data.messages.length > 0 && (
          <>
            <ul aria-label="Messages" className="divide-y divide-line">
              {data.messages.map((m, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: refused ones have no ID.
                <MessageItem key={`${m.id}-${m.to}-${m.by}-${i}`} message={m} />
              ))}
            </ul>
            {data.more && (
              <p className="text-sm text-fg-muted">
                There are more, which are older. Look for an address to find them.
              </p>
            )}
          </>
        )}
      </div>
    </Card>
  );
}

function MessageItem({ message: m }: { message: Message }) {
  const { label, tone, more } = describeMessage(m);
  return (
    <li className="flex flex-col gap-1 py-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={tone}>{label}</Badge>
        <span className="min-w-0 break-all">
          {m.from || "A report of failure"} <span aria-hidden>→</span>
          <span className="sr-only">to</span> {m.to || "somebody"}
          {m.by && m.by !== m.to && <span className="text-fg-muted"> (by {m.by})</span>}
        </span>
        <time className="ml-auto text-sm text-fg-muted">{formatTime(m.at)}</time>
      </div>
      {more && <p className="text-sm text-fg-muted wrap-anywhere">{more}</p>}
    </li>
  );
}
