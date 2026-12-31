// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { HelpService, type MyTicket, TicketState } from "@innkeeper/api";
import { Badge, Button, Card, Notice, SegmentedControl, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { myStates, topicLabels } from "../../lib/support.ts";
import { AddFiles, FilesOf, filesWait, Secret, useAddedFiles } from "./Files.tsx";
import { Message, Messages } from "./Messages.tsx";

/** One ticket, for whoever asked. */
export function HelpTicket({ id }: { id: string }) {
  const { data, error, refetch } = useQuery(
    HelpService.method.readMyTicket,
    { id },
    { refetchInterval: (q) => (filesWait(q.state.data?.messages) ? 5000 : 30_000) },
  );
  const queries = useQueryClient();
  const back = (
    <Link to="/panel/help" className="text-sm text-fg-muted underline-offset-4 hover:underline">
      All your tickets
    </Link>
  );
  if (error) {
    return (
      <div className="flex flex-col gap-4">
        <p>{back}</p>
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </div>
    );
  }
  if (!data?.ticket) return <p className="text-fg-muted">Loading…</p>;
  const t = data.ticket;
  const changed = async () => {
    await queries.invalidateQueries({ refetchType: "none" });
    await refetch();
  };
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <p>{back}</p>
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-words">{t.subject}</h1>
          <Badge tone={myStates[t.state].tone}>{myStates[t.state].label}</Badge>
        </div>
        <p className="break-words text-fg-muted">
          {[
            t.number,
            topicLabels[t.topic],
            t.about,
            t.customer,
            !t.mine && t.askedBy && `asked by ${t.askedBy}`,
          ]
            .filter(Boolean)
            .join(", ")}
        </p>
        {data.passedFrom && (
          <p className="text-sm">
            You ask your host here about{" "}
            <Link
              to="/console/support/$ticketId"
              params={{ ticketId: data.passedFrom.id }}
              className="underline underline-offset-4"
            >
              {data.passedFrom.number}
            </Link>
            , from a customer of yours. They do not read this.
          </p>
        )}
        {data.follows && (
          <p className="text-sm">
            It goes on from{" "}
            <Link
              to="/panel/help/$ticketId"
              params={{ ticketId: data.follows.id }}
              className="underline underline-offset-4"
            >
              {data.follows.number}
            </Link>
            .
          </p>
        )}
      </div>
      <Messages>
        {data.messages.map((m) => (
          <Message
            key={m.id}
            from={m.fromHost ? "them" : "me"}
            name={m.name || (m.fromHost ? "Your host" : "Somebody who left")}
            about={m.fromHost && m.name ? "of your host" : undefined}
            at={m.at}
            text={m.text}
            links={m.fromHost}
          >
            <FilesOf files={m.files} leftOut={m.leftOut} />
            {m.hadSecret && (
              <p className="text-fg-muted">
                {m.secretThere
                  ? "You sent something secret with it. It is erased when the ticket is closed."
                  : "You sent something secret with it. It is erased."}
              </p>
            )}
          </Message>
        ))}
      </Messages>
      {t.state === TicketState.CLOSED && !t.rated && <Rate id={t.id} onDone={changed} />}
      {t.rated && <p className="text-sm text-fg-muted">Thank you for saying whether it helped.</p>}
      <Answer key={t.id} ticket={t} onDone={changed} />
    </div>
  );
}

function Answer({ ticket: t, onDone }: { ticket: MyTicket; onDone: () => Promise<void> }) {
  const client = createClient(HelpService, useTransport());
  const navigate = useNavigate();
  const [text, setText] = useState("");
  const [secret, setSecret] = useState("");
  const added = useAddedFiles();
  const [busy, setBusy] = useState<"answer" | "close">();
  const [error, setError] = useState<string>();
  const closed = t.state === TicketState.CLOSED;

  async function run(what: "answer" | "close", action: () => Promise<unknown>) {
    if (busy) return;
    setBusy(what);
    setError(undefined);
    try {
      await action();
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const answer = (event: FormEvent) => {
    event.preventDefault();
    void run("answer", async () => {
      const { id } = await client.answerMyTicket({
        id: t.id,
        text,
        fileIds: added.ids,
        secret,
      });
      setText("");
      setSecret("");
      added.clear();
      // After a long time, a new one has begun.
      if (id !== t.id) await navigate({ to: "/panel/help/$ticketId", params: { ticketId: id } });
    });
  };
  return (
    <form aria-label="Write something" onSubmit={answer} className="flex flex-col gap-3">
      <TextArea
        label={closed ? "Is it not done yet?" : "Your answer"}
        hint={
          closed
            ? "Write what is missing, and it goes on. Write no passwords here."
            : "Write no passwords here."
        }
        required
        rows={5}
        maxLength={20_000}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onPaste={added.paste}
      />
      <AddFiles added={added} />
      <Secret value={secret} onChange={setSecret} />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap items-center gap-3">
        <Button type="submit" variant="primary" busy={busy === "answer"} disabled={!!added.coming}>
          Send
        </Button>
        {!closed && (
          <Button
            busy={busy === "close"}
            onClick={() => void run("close", () => client.closeMyTicket({ id: t.id }))}
          >
            It is done: close it
          </Button>
        )}
        <span className="text-sm text-fg-muted">Asked on {formatTime(t.createdAt)}</span>
      </div>
    </form>
  );
}

/** Whether it has helped: asked once. */
function Rate({ id, onDone }: { id: string; onDone: () => Promise<void> }) {
  const client = createClient(HelpService, useTransport());
  const [helped, setHelped] = useState<boolean>();
  const [why, setWhy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function send(event: FormEvent) {
    event.preventDefault();
    if (busy || helped === undefined) return;
    setBusy(true);
    setError(undefined);
    try {
      await client.rateMyTicket({ id, helped, why });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Card title="Did that help?">
      <form aria-label="Did that help?" onSubmit={send} className="flex flex-col gap-3">
        <SegmentedControl
          legend="Did that help?"
          hideLegend
          name="helped"
          value={helped === undefined ? "" : helped ? "yes" : "no"}
          onChange={(v) => setHelped(v === "yes")}
          options={[
            { value: "yes", label: "Yes" },
            { value: "no", label: "No" },
          ]}
        />
        {helped !== undefined && (
          <>
            <TextArea
              label={
                helped
                  ? "What was good? You can leave it empty."
                  : "What was missing? You can leave it empty."
              }
              rows={3}
              maxLength={1000}
              value={why}
              onChange={(e) => setWhy(e.target.value)}
            />
            <div>
              <Button type="submit" variant="primary" busy={busy}>
                Say so
              </Button>
            </div>
          </>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Card>
  );
}
