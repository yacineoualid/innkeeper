// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type AskProposal, DeskAiService, type DraftedAnswer } from "@innkeeper/api";
import { Button, Notice, Spinner } from "@innkeeper/ui";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { Look, type Looked, seenIn } from "./Look.tsx";
import { Proposal } from "./Proposal.tsx";

/** How much of what somebody has written can say what the answer is to be. */
const maxWish = 2000;

/**
 * Has a language model draft the answer to a ticket (ADR-0056, decisions 7 to 9). The draft goes into the
 * field in which somebody writes. What they have written there before says what the answer is to be. Nothing
 * if nobody has turned that on.
 */
export function Draft({
  ticketId,
  text,
  onText,
}: {
  ticketId: string;
  text: string;
  onText: (text: string) => void;
}) {
  const transport = useTransport();
  const desk = useQuery(DeskAiService.method.readDeskAi, {}, { retry: false }).data;
  const [looks, setLooks] = useState<Looked[]>([]);
  const [draft, setDraft] = useState<DraftedAnswer>();
  const [proposals, setProposals] = useState<AskProposal[]>([]);
  const [before, setBefore] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const abort = useRef<AbortController>(undefined);
  // What stands in the field when the draft comes: somebody may have gone on writing.
  const latest = useRef(text);
  useEffect(() => {
    latest.current = text;
  }, [text]);

  // Whoever leaves the page waits for nothing any more.
  useEffect(() => () => abort.current?.abort(), []);

  if (!desk?.on) return null;
  const wish = text.trim();

  async function run() {
    const signal = new AbortController();
    abort.current = signal;
    setBusy(true);
    setError(undefined);
    setDraft(undefined);
    setLooks([]);
    setProposals([]);
    try {
      let done: DraftedAnswer | undefined;
      const stream = createClient(DeskAiService, transport).draftAnswer(
        { ticketId, wish },
        { signal: signal.signal },
      );
      for await (const { part } of stream) {
        if (part.case === "looks") {
          const { id, title } = part.value;
          setLooks((all) => [...all, { id, title, failed: false }]);
        } else if (part.case === "saw") {
          const saw = part.value;
          setLooks((all) => all.map((l) => seenIn(l, saw)));
        } else if (part.case === "proposal") {
          const proposal = part.value;
          setProposals((all) => [...all, proposal]);
        } else if (part.case === "draft") done = part.value;
      }
      if (!done) throw new Error("The draft broke off.");
      setBefore(latest.current);
      setDraft(done);
      if (done.text) onText(done.text);
    } catch (e) {
      if (!signal.signal.aborted) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section aria-label="A draft by a language model" className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3">
        {busy ? (
          <Button size="sm" onClick={() => abort.current?.abort()}>
            Stop
          </Button>
        ) : (
          <Button
            size="sm"
            disabled={!!desk.problem || wish.length > maxWish}
            onClick={() => void run()}
          >
            {draft ? "Draft it anew" : wish ? "Make an answer of this" : "Draft an answer"}
          </Button>
        )}
        <p role="status" className="flex items-center gap-2 text-sm text-fg-muted">
          {busy ? (
            <>
              <Spinner size={14} />
              {looks.length === 0 ? "Reading the ticket…" : "Going on…"}
            </>
          ) : (
            desk.problem && `It cannot be used now: ${desk.problem}.`
          )}
        </p>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {draft && !busy && (
        <Notice tone="info" title="A language model wrote this. Read it before you send it.">
          <div className="flex flex-col gap-3">
            {draft.forStaff && (
              <p className="break-words whitespace-pre-wrap">For you alone: {draft.forStaff}</p>
            )}
            {!draft.text && <p>It has no answer to propose.</p>}
            {draft.addressesToCheck.length > 0 && (
              <div className="text-warning-fg">
                <p className="font-medium">Check before you send it where this leads:</p>
                <ul className="list-disc pl-5">
                  {draft.addressesToCheck.map((a) => (
                    <li key={a} className="break-all">
                      {a}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {before.trim() && draft.text && (
              <div>
                <Button
                  size="sm"
                  onClick={() => {
                    onText(before);
                    setDraft(undefined);
                  }}
                >
                  Put back what I had written
                </Button>
              </div>
            )}
          </div>
        </Notice>
      )}
      {!busy && proposals.map((p) => <Proposal key={p.id} proposal={p} />)}
      {looks.length > 0 && (
        <ul aria-label="What the model looked at" className="flex flex-col gap-1">
          {looks.map((l) => (
            <li key={l.id}>
              <Look look={l} over={!busy} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
