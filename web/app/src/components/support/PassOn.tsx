// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  DeskService,
  type ReadTicketResponse,
  type Ticket,
  TicketMessageKind,
  type TicketTopic,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { myStates, topicLabels, topics } from "../../lib/support.ts";
import { useAction } from "../domains/useAction.ts";
import { AddFiles, useAddedFiles } from "./Files.tsx";

/** What the customer wrote last, as something that is repeated. */
function repeats(data: ReadTicketResponse): string {
  const last = data.messages.findLast((m) => m.kind === TicketMessageKind.CUSTOMER && !m.hidden);
  if (!last?.text) return "";
  return `\n\n${last.text
    .split("\n")
    .map((l) => `> ${l}`.trimEnd())
    .join("\n")}`;
}

/** A reseller asks the host about what a customer of theirs has asked (ADR-0068, decision 20). */
export function PassOn({
  data,
  ticket: t,
  canAnswer,
  onDone,
}: {
  data: ReadTicketResponse;
  ticket: Ticket;
  canAnswer: boolean;
  onDone: () => Promise<unknown>;
}) {
  const desk = createClient(DeskService, useTransport());
  const { busy, error, run } = useAction(onDone);
  const [asks, setAsks] = useState(false);
  const [topic, setTopic] = useState(t.topic);
  const [subject, setSubject] = useState(t.subject);
  const [text, setText] = useState("");
  const added = useAddedFiles();
  if (!canAnswer && data.passedOn.length === 0) return null;
  return (
    <Card
      title="Your host"
      description="Ask your host about it. The customer does not hear of that, and gets the answer from you."
    >
      <div className="flex flex-col gap-4">
        {data.passedOn.length > 0 && (
          <ul aria-label="Asked of your host" className="flex flex-col gap-2 text-sm">
            {data.passedOn.map((p) => (
              <li key={p.id} className="flex flex-wrap items-center gap-2">
                <Link
                  to="/panel/help/$ticketId"
                  params={{ ticketId: p.id }}
                  className="underline underline-offset-4"
                >
                  {p.number}
                </Link>
                <Badge tone={myStates[p.state].tone}>{myStates[p.state].label}</Badge>
              </li>
            ))}
          </ul>
        )}
        {asks ? (
          <form
            aria-label="Ask your host"
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void run(
                "ask",
                () => desk.passTicketOn({ id: t.id, topic, subject, text, fileIds: added.ids }),
                async () => {
                  setAsks(false);
                  added.clear();
                  await onDone();
                },
              );
            }}
            className="flex flex-col gap-4"
          >
            <div className="grid items-start gap-4 sm:grid-cols-[1fr_auto]">
              <Field
                label="Subject"
                required
                maxLength={150}
                autoComplete="off"
                value={subject}
                onChange={(e) => setSubject(e.target.value)}
              />
              <SelectField
                label="About"
                value={topic}
                onChange={(e) => setTopic(Number(e.target.value) as TicketTopic)}
              >
                {topics.map((x) => (
                  <option key={x} value={x}>
                    {topicLabels[x]}
                  </option>
                ))}
              </SelectField>
            </div>
            <TextArea
              label="What your host is to know"
              hint="What the customer wrote last is below. Take out what is not for your host."
              required
              rows={8}
              maxLength={20_000}
              value={text}
              onChange={(e) => setText(e.target.value)}
              onPaste={added.paste}
            />
            <AddFiles added={added} />
            <div className="flex flex-wrap gap-3">
              <Button
                type="submit"
                variant="primary"
                busy={busy !== ""}
                disabled={!text.trim() || !!added.coming}
              >
                Ask your host
              </Button>
              <Button disabled={busy !== ""} onClick={() => setAsks(false)}>
                Cancel
              </Button>
            </div>
          </form>
        ) : (
          canAnswer && (
            <div>
              <Button
                onClick={() => {
                  setText(repeats(data));
                  setAsks(true);
                }}
              >
                Pass it on…
              </Button>
            </div>
          )
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
