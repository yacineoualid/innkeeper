// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { DeskAiService, type Ticket, TicketTopic } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { Sparkles } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { topicLabels } from "../../lib/support.ts";

/** The name of a language in English, or its code if nobody knows it. */
export function languageName(code: string): string {
  try {
    return new Intl.DisplayNames(["en"], { type: "language", fallback: "code" }).of(code) ?? code;
  } catch {
    return code;
  }
}

/**
 * What a language model says of a new ticket, in a line (ADR-0056, decision 13). It decides nothing: the
 * list keeps its order.
 */
export function FirstLookLine({ ticket: t }: { ticket: Ticket }) {
  const look = t.firstLook;
  if (!look) return null;
  const more = [
    look.language && look.language !== "en" && `in ${languageName(look.language)}`,
    look.urgent && `sounds urgent: “${look.urgent}”`,
  ].filter(Boolean);
  return (
    <p className="flex items-start gap-2 break-words text-fg-muted">
      <Sparkles aria-hidden size={14} className="mt-0.5 shrink-0" />
      <span className="min-w-0">
        <span className="sr-only">A language model says: </span>
        {look.line}
        {more.length > 0 && ` (${more.join(", ")})`}
      </span>
    </p>
  );
}

/** Offers what kind of question it seems to be, if that is another one. It takes a click. */
export function OtherTopic({
  ticket: t,
  onTopic,
}: {
  ticket: Ticket;
  onTopic: (topic: TicketTopic) => Promise<unknown>;
}) {
  const [busy, setBusy] = useState(false);
  const topic = t.firstLook?.topic ?? TicketTopic.UNSPECIFIED;
  if (topic === TicketTopic.UNSPECIFIED || topic === t.topic) return null;
  return (
    <p className="flex flex-wrap items-center gap-3 text-sm">
      It seems to be about “{topicLabels[topic]}”.
      <Button
        size="sm"
        busy={busy}
        onClick={async () => {
          setBusy(true);
          await onTopic(topic);
          setBusy(false);
        }}
      >
        File it there
      </Button>
    </p>
  );
}

/** From how many messages on a ticket is long. */
const long = 5;

/** A long ticket, summed up with a click (ADR-0056, decision 15). */
export function Summary({ ticketId, messages }: { ticketId: string; messages: number }) {
  const transport = useTransport();
  const on = useQuery(DeskAiService.method.readDeskAi, {}, { retry: false }).data;
  const enabled = !!on?.on && messages >= long;
  const { data, refetch } = useQuery(
    DeskAiService.method.readTicketSummary,
    { ticketId },
    { enabled, retry: false },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (!enabled || on.problem) return null;
  const s = data?.summary;
  async function run() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(DeskAiService, transport).sumTicketUp({ ticketId });
      await refetch();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s) {
    return (
      <div className="flex flex-col items-start gap-2">
        <Button size="sm" busy={busy} onClick={() => void run()}>
          Sum it up
        </Button>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    );
  }
  return (
    <Card title="In short" description={`A language model wrote this on ${formatTime(s.at)}.`}>
      <div className="flex flex-col gap-3 text-sm break-words">
        <p>{s.asked}</p>
        <Points title="So far" points={s.done} />
        <Points title="Open" points={s.open} />
      </div>
    </Card>
  );
}

function Points({ title, points }: { title: string; points: string[] }) {
  if (points.length === 0) return null;
  return (
    <div>
      <p className="font-medium">{title}</p>
      <ul className="list-disc pl-5">
        {points.map((p, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: the list does not change
          <li key={i}>{p}</li>
        ))}
      </ul>
    </div>
  );
}
