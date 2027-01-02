// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type AnswerTogetherResponse, BesideService, type Ticket } from "@innkeeper/api";
import { Button, Checkbox, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { useSide } from "../../lib/side.tsx";
import { useAction } from "../domains/useAction.ts";
import { PutPage } from "./Pages.tsx";
import { PutIn, wordsHint } from "./Saved.tsx";

/** Gives the same answer in several tickets. Each gets it as its own. */
export function Together({
  tickets,
  onDone,
  onCancel,
}: {
  tickets: Ticket[];
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const { staff } = useSide();
  const client = createClient(BesideService, useTransport());
  const [text, setText] = useState("");
  const [close, setClose] = useState(false);
  const [done, setDone] = useState<AnswerTogetherResponse>();
  const { busy, error, run } = useAction(onDone);
  const n = tickets.length;
  if (done) {
    return (
      <Notice
        tone={done.leftOut.length ? "warning" : "success"}
        action={
          <Button size="sm" onClick={onCancel}>
            Good
          </Button>
        }
      >
        {done.answered === 1 ? "One ticket has" : `${done.answered} tickets have`} your answer.
        {done.leftOut.length > 0 &&
          ` Somebody has written meanwhile in ${done.leftOut.join(", ")}: your answer waits there, for you to read first what is new.`}
      </Notice>
    );
  }
  return (
    <form
      aria-label="Answer several together"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void run("send", async () => {
          setDone(
            await client.answerTogether({
              tickets: tickets.map((t) => ({ ticketId: t.id, seenId: t.lastMessageId })),
              text,
              close,
            }),
          );
        });
      }}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5"
    >
      <h2 className="text-lg font-semibold">The same answer for several</h2>
      <p className="text-sm break-words">
        {n === 0
          ? "Choose the tickets in the list that get the same answer, such as after a fault. Each customer gets it as their own, and hears nothing of the others."
          : `For ${tickets.map((t) => t.subject).join(", ")}`}
      </p>
      <TextArea
        label="The answer for each"
        hint={wordsHint}
        required
        rows={6}
        maxLength={20_000}
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="-mx-3 -my-2 flex flex-wrap">
        <PutIn ticketId="" text={text} onText={setText} />
        {staff && <PutPage text={text} onText={setText} />}
      </div>
      <Checkbox
        label="Close them, too"
        checked={close}
        onChange={(e) => setClose(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button
          type="submit"
          variant="primary"
          busy={busy === "send"}
          disabled={n === 0 || !text.trim()}
        >
          {n === 1 ? "Send it to one ticket" : `Send it to ${n} tickets`}
        </Button>
        <Button disabled={busy !== ""} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
