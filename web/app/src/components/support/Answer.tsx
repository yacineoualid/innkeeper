// SPDX-License-Identifier: AGPL-3.0-only

import { type Client, createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { DeskService, type ReadTicketResponse, type Ticket } from "@innkeeper/api";
import { Button, Notice, SegmentedControl, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Paperclip } from "lucide-react";
import { type FormEvent, type RefObject, useCallback, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useSide } from "../../lib/side.tsx";
import { useDraft } from "../ai/Draft.tsx";
import { AddedFiles, AddFile, useAddedFiles } from "./Files.tsx";
import { PutPage } from "./Pages.tsx";
import { leftIn, PutIn } from "./Saved.tsx";

type Desk = Client<typeof DeskService>;

/** How long after the last key what is written is kept. */
const keepAfter = 1500;

/**
 * Keeps what somebody writes, so that it is not lost, and others see that they write: some time after
 * the last key, and at once when they leave the page, or when keep is called.
 */
function useKept(desk: Desk, id: string, text: string, kept: string) {
  const last = useRef(kept);
  const written = useRef(text);
  written.current = text;
  const keep = useCallback(async () => {
    if (written.current === last.current) return;
    last.current = written.current;
    try {
      await desk.keepAnswer({ id, text: written.current });
    } catch {
      // The next key tries again. The text is still there.
      last.current = "";
    }
  }, [desk, id]);
  useEffect(() => {
    if (text === last.current) return;
    const timer = setTimeout(() => void keep(), keepAfter);
    return () => clearTimeout(timer);
  }, [text, keep]);
  useEffect(() => () => void keep(), [keep]);
  return { last, keep };
}

/** What somebody answers, or notes for those who answer, too. */
export function Answer({
  data,
  ticket: t,
  keep,
  onDone,
  onSent,
}: {
  data: ReadTicketResponse;
  ticket: Ticket;
  /** Gets what keeps the answer now. */
  keep: RefObject<() => Promise<void>>;
  onDone: () => Promise<unknown>;
  /** It is sent: whoever answers goes on to the next one. */
  onSent: () => Promise<unknown>;
}) {
  const { staff } = useSide();
  const transport = useTransport();
  const [desk] = useState(() => createClient(DeskService, transport));
  const queries = useQueryClient();
  const newest = data.messages.at(-1);
  const [text, setText] = useState(data.draft);
  // What they have seen: what comes in while they write does not count before they say so.
  const [seen, setSeen] = useState(newest?.id ?? "");
  const added = useAddedFiles();
  const [kind, setKind] = useState<"them" | "note">("them");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  const { last: kept, keep: keepNow } = useKept(desk, t.id, text, data.draft);
  useEffect(() => {
    keep.current = keepNow;
  }, [keep, keepNow]);
  const draft = useDraft({ ticketId: t.id, text, onText: setText, enabled: staff });
  const noteFor = staff ? "Only for the staff" : "Only for your team";
  const writing = text.trim() !== "";
  const since = data.messages.slice(data.messages.findIndex((m) => m.id === seen) + 1);
  const news = writing ? since.findLast((m) => !m.mine) : undefined;
  if (newest && newest.id !== seen && !news) setSeen(newest.id);
  const problems = data.people.filter((p) => p.problem);
  const reached = data.people.filter((p) => !p.problem);

  async function run(what: string, action: () => Promise<unknown>): Promise<boolean> {
    if (busy) return false;
    setBusy(what);
    setError(undefined);
    try {
      await action();
      await queries.invalidateQueries({ refetchType: "none" });
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      await onDone();
      setBusy("");
    }
  }
  const send = async (close: boolean) => {
    const sent = await run(close ? "close" : "answer", async () => {
      await desk.answerTicket({ id: t.id, text, seenId: seen, close, fileIds: added.ids });
      kept.current = "";
      setText("");
      added.clear();
    });
    if (sent) await onSent();
  };
  return (
    <section aria-label="Your answer" className="flex flex-col gap-3">
      {data.drafts.map((d) => (
        <Notice key={d.name} tone="warning">
          {d.name} has begun an answer, on {formatTime(d.at)}.
        </Notice>
      ))}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">{kind === "note" ? "A note" : "Your answer"}</h3>
        <SegmentedControl
          legend="Who reads it"
          hideLegend
          name="kind"
          value={kind}
          onChange={setKind}
          options={[
            { value: "them", label: "For them" },
            { value: "note", label: noteFor },
          ]}
        />
      </div>
      {kind === "note" ? (
        <form
          aria-label="A note"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run("note", async () => {
              await desk.noteTicket({ id: t.id, text: note });
              setNote("");
              setKind("them");
            });
          }}
          className="flex flex-col gap-3"
        >
          <TextArea
            label={
              staff ? "Only the staff read this" : "Only your team and your host’s staff read this"
            }
            required
            rows={5}
            maxLength={20_000}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
          <div>
            <Button type="submit" variant="primary" busy={busy === "note"}>
              Keep the note
            </Button>
          </div>
        </form>
      ) : (
        <form
          aria-label="Your answer"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void send(false);
          }}
          className="flex flex-col gap-3"
        >
          <TextArea
            label={
              reached.length > 0 ? `To ${reached.map((p) => p.name || p.email).join(", ")}` : "Text"
            }
            hint={
              data.emails
                ? reached.some((p) => p.outside)
                  ? "They get it by email."
                  : "They get it by email, and find it in their panel."
                : "They find it in their panel. There is no relay for emails, so they do not hear of it."
            }
            required
            rows={7}
            maxLength={20_000}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onPaste={added.paste}
          />
          <div className="-mx-3 flex flex-wrap gap-y-1">
            {draft.button}
            <PutIn ticketId={t.id} text={text} onText={setText} />
            {staff && <PutPage text={text} onText={setText} />}
            <AddFile added={added} variant="ghost" className="font-medium">
              <Paperclip aria-hidden size={17} className="text-fg-muted" />A file
            </AddFile>
          </div>
          {draft.below}
          <AddedFiles added={added} />
          {leftIn(text).length > 0 && (
            <p className="text-sm text-warning-fg">
              Nobody knows what to put in for {leftIn(text).join(" and ")}. Write it yourself.
            </p>
          )}
          {problems.map((p) => (
            <p key={p.email} className="text-sm [overflow-wrap:anywhere] text-warning-fg">
              {p.name}, {p.email}: {p.problem}
            </p>
          ))}
          {news && (
            <Notice
              tone="warning"
              action={
                <Button size="sm" onClick={() => setSeen(newest?.id ?? "")}>
                  I have read it
                </Button>
              }
            >
              {news.name || "Somebody"} has written something since you began.
            </Notice>
          )}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2.5">
            <Button
              type="submit"
              variant="primary"
              busy={busy === "answer"}
              disabled={!!news || !writing || !!added.coming}
            >
              Send
            </Button>
            <Button
              busy={busy === "close"}
              disabled={!!news || !writing || !!added.coming}
              onClick={() => void send(true)}
            >
              Send, and close it
            </Button>
            <span className="text-sm text-fg-muted">Then the next one that waits opens.</span>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}
