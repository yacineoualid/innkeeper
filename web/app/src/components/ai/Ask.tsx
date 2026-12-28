// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Ai, AiService, type AskProposal } from "@innkeeper/api";
import { Button, Card, Notice, PrimaryButton, Spinner, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { dollars, providerName } from "../../lib/ai.ts";
import { errorMessage } from "../../lib/errors.ts";
import { Answer } from "./Answer.tsx";
import { Look, type Looked, seenIn } from "./Look.tsx";
import { Proposal } from "./Proposal.tsx";

type Piece =
  | { kind: "text"; text: string }
  | ({ kind: "look" } & Looked)
  | { kind: "proposal"; proposal: AskProposal };

interface Turn {
  id: number;
  question: string;
  pieces: Piece[];
  state: "open" | "done" | "stopped" | "failed";
  problem?: string;
  cost?: bigint;
}

const ideas = [
  "Is anything wrong right now?",
  "Which project uses the most memory, and does it reach its limit?",
  "What went wrong with the last backups?",
];

/** Asks a language model about the servers and projects (ADR-0042, decision 9). */
export function Ask({ ai }: { ai: Ai }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [turns, setTurns] = useState<Turn[]>([]);
  const [question, setQuestion] = useState("");
  const [conversation, setConversation] = useState("");
  const abort = useRef<AbortController>(undefined);
  const field = useRef<HTMLTextAreaElement>(null);
  const busy = turns.at(-1)?.state === "open";

  // Whoever leaves the page waits for nothing any more.
  useEffect(() => () => abort.current?.abort(), []);

  const change = (id: number, how: (t: Turn) => Turn) =>
    setTurns((all) => all.map((t) => (t.id === id ? how(t) : t)));

  async function ask(text: string) {
    const id = turns.length;
    const signal = new AbortController();
    abort.current = signal;
    setTurns((all) => [...all, { id, question: text, pieces: [], state: "open" }]);
    setQuestion("");
    let ended = false;
    try {
      const stream = createClient(AiService, transport).ask(
        { conversationId: conversation, question: text },
        { signal: signal.signal },
      );
      for await (const { part } of stream) {
        switch (part.case) {
          case "begun":
            setConversation(part.value.conversationId);
            break;
          case "text":
            change(id, (t) => ({ ...t, pieces: addText(t.pieces, part.value) }));
            break;
          case "looks": {
            const { id: look, title } = part.value;
            change(id, (t) => ({
              ...t,
              pieces: [...t.pieces, { kind: "look", id: look, title, failed: false }],
            }));
            break;
          }
          case "saw": {
            const saw = part.value;
            change(id, (t) => ({
              ...t,
              pieces: t.pieces.map((p) => (p.kind === "look" ? seenIn(p, saw) : p)),
            }));
            break;
          }
          case "proposal": {
            const proposal = part.value;
            change(id, (t) => ({ ...t, pieces: [...t.pieces, { kind: "proposal", proposal }] }));
            break;
          }
          case "ended":
            ended = true;
            change(id, (t) => ({ ...t, state: "done", cost: part.value.cost }));
            break;
        }
      }
      if (!ended) throw new Error("The answer broke off.");
    } catch (e) {
      if (signal.signal.aborted) change(id, (t) => ({ ...t, state: "stopped" }));
      else change(id, (t) => ({ ...t, state: "failed", problem: errorMessage(e) }));
    }
    void queries.invalidateQueries();
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    const text = question.trim();
    if (text && !busy) void ask(text);
  }

  return (
    <div className="flex flex-col gap-4">
      {turns.map((t) => (
        <TurnCard key={t.id} turn={t} />
      ))}
      <Card title={turns.length > 0 ? "Ask on" : "Your question"}>
        <form onSubmit={submit} className="flex flex-col gap-3">
          <TextArea
            ref={field}
            label="Question"
            rows={3}
            maxLength={8000}
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
              }
            }}
            hint="Enter asks, and Shift and Enter begins a new line."
          />
          {turns.length === 0 && (
            <ul aria-label="Questions to begin with" className="flex flex-wrap gap-2">
              {ideas.map((i) => (
                <li key={i}>
                  <Button
                    size="sm"
                    onClick={() => {
                      setQuestion(i);
                      field.current?.focus();
                    }}
                  >
                    {i}
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <div className="flex flex-wrap items-center gap-3">
            {busy ? (
              <Button onClick={() => abort.current?.abort()}>Stop</Button>
            ) : (
              <PrimaryButton disabled={question.trim() === ""}>Ask</PrimaryButton>
            )}
            {turns.length > 0 && !busy && (
              <Button
                onClick={() => {
                  setTurns([]);
                  setConversation("");
                  field.current?.focus();
                }}
              >
                Begin a new conversation
              </Button>
            )}
          </div>
        </form>
      </Card>
      <WhatHappens ai={ai} />
    </div>
  );
}

function addText(pieces: Piece[], text: string): Piece[] {
  const last = pieces.at(-1);
  if (last?.kind !== "text") return [...pieces, { kind: "text", text }];
  return [...pieces.slice(0, -1), { kind: "text", text: last.text + text }];
}

function TurnCard({ turn }: { turn: Turn }) {
  const open = turn.state === "open";
  return (
    <article
      aria-label={turn.question}
      aria-busy={open}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5"
    >
      <h2 className="font-semibold break-words whitespace-pre-wrap">{turn.question}</h2>
      {turn.pieces.map((p, i) =>
        p.kind === "text" ? (
          // biome-ignore lint/suspicious/noArrayIndexKey: an answer only grows at its end
          <Answer key={i} text={p.text} />
        ) : p.kind === "proposal" ? (
          <Proposal key={p.proposal.id} proposal={p.proposal} />
        ) : (
          <Look key={p.id} look={p} over={!open} />
        ),
      )}
      {turn.problem && <Notice tone="danger">{turn.problem}</Notice>}
      <p role="status" className="text-sm text-fg-muted">
        {open && (
          <span className="flex items-center gap-2">
            <Spinner />
            {turn.pieces.length === 0 ? "Thinking…" : "Going on…"}
          </span>
        )}
        {turn.state === "stopped" && "Stopped."}
        {turn.state === "done" && (turn.cost ? `Answered for ${dollars(turn.cost)}.` : "Answered.")}
      </p>
    </article>
  );
}

function WhatHappens({ ai }: { ai: Ai }) {
  const free = ai.settings?.inputPrice === 0n && ai.settings.outputPrice === 0n;
  return (
    <div className="flex flex-col gap-2 text-sm text-fg-muted">
      <p>
        It can look at servers, projects and logs as you can, but not at files, mail or databases.
        It can change nothing by itself: at most, it proposes a step that you do with a click. It
        can be wrong and sound sure of it: what it looked at is there to check.
      </p>
      <p>
        What it reads goes to {providerName(ai.provider)} ({ai.model}).{" "}
        {ai.settings?.sendPeople
          ? "Secrets are taken out first."
          : "Secrets are taken out first, and email and IP addresses get other names."}{" "}
        All of it is kept here for 90 days.
        {!free &&
          ` This month, ${dollars(ai.spent)} of ${dollars(ai.settings?.monthlyBudget ?? 0n)} are spent.`}
      </p>
    </div>
  );
}
