// SPDX-License-Identifier: AGPL-3.0-only

import { type Client, createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BesideService,
  DeskService,
  type ReadTicketResponse,
  TeamService,
  type Ticket,
  type TicketMessage,
  TicketMessageKind,
  TicketState,
  type TicketTopic,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type FormEvent, type RefObject, useCallback, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useSide } from "../../lib/side.tsx";
import { topicLabels, topics } from "../../lib/support.ts";
import { Draft } from "../ai/Draft.tsx";
import { FirstLookLine, OtherTopic, Summary } from "../ai/FirstLook.tsx";
import { useAction } from "../domains/useAction.ts";
import { useStepUp } from "../StepUp.tsx";
import { Beside, useBeside } from "./Beside.tsx";
import { ByEmail, WhoseIsIt, Writers } from "./ByEmail.tsx";
import { deskState, whoOf } from "./Desk.tsx";
import { AddFiles, FilesOf, filesWait, useAddedFiles } from "./Files.tsx";
import { type From, Message, Messages } from "./Messages.tsx";
import { PutPage } from "./Pages.tsx";
import { PassOn } from "./PassOn.tsx";
import { leftIn, PutIn } from "./Saved.tsx";

type Desk = Client<typeof DeskService>;

const fromOf: Record<TicketMessageKind, From> = {
  [TicketMessageKind.UNSPECIFIED]: "them",
  [TicketMessageKind.CUSTOMER]: "them",
  [TicketMessageKind.STAFF]: "me",
  [TicketMessageKind.NOTE]: "note",
};

/** One ticket, for those who answer it, and for the staff who read what a reseller answers. */
export function DeskTicket({
  id,
  canAnswer: mayAnswer,
  canLook,
  canBill,
  canWrite = false,
  myId,
}: {
  id: string;
  canAnswer: boolean;
  /** Whether they may look at the panel as a customer. */
  canLook: boolean;
  /** Whether they may see bills, and what is paid for. */
  canBill: boolean;
  /** Whether they may write help pages. */
  canWrite?: boolean;
  myId: string | undefined;
}) {
  const { staff } = useSide();
  // Keeps the answer that somebody has begun.
  const keep = useRef(async () => {});
  const desk = createClient(DeskService, useTransport());
  const { data, error, refetch, isFetchedAfterMount } = useQuery(
    DeskService.method.readTicket,
    { id },
    {
      refetchInterval: (q) => (filesWait(q.state.data?.messages) ? 5000 : 15_000),
      staleTime: 0,
    },
  );
  const back = (
    <Link
      to="/console/support"
      className="text-sm text-fg-muted underline-offset-4 hover:underline"
    >
      All tickets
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
  // What is there from before has no draft that was kept since.
  if (!data?.ticket || !isFetchedAfterMount) return <p className="text-fg-muted">Loading…</p>;
  const t = data.ticket;
  const state = deskState(t, staff);
  // Two who answer know nothing of each other.
  const canAnswer = mayAnswer && (!staff || t.resellerId === "");
  return (
    <div className="flex flex-col gap-6">
      {staff && t.resellerId !== "" && (
        <Notice tone="info">
          {t.resellerName} looks after this customer, and answers here. Write to them if something
          is to change.
        </Notice>
      )}
      <div className="flex flex-col gap-2">
        <p>{back}</p>
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-words">{t.subject}</h1>
          <Badge tone={state.tone}>{state.label}</Badge>
          {t.down && <Badge tone="danger">A site is down now</Badge>}
          {t.onTop && <Badge tone="info">On top</Badge>}
        </div>
        <p className="break-words text-fg-muted">
          {[t.number, topicLabels[t.topic], `asked on ${formatTime(t.createdAt)}`].join(", ")}
        </p>
        <Whose ticket={t} />
        <Before data={data} />
        <div className="text-sm">
          <FirstLookLine ticket={t} />
        </div>
        {canAnswer && (
          <OtherTopic
            ticket={t}
            onTopic={async (topic) => {
              await desk.changeTicket({ id: t.id, topic, onTop: t.onTop });
              await refetch();
            }}
          />
        )}
      </div>
      {canAnswer && staff && <Summary ticketId={t.id} messages={data.messages.length} />}
      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
        <div className="flex min-w-0 flex-col gap-6">
          <Messages>
            {data.messages.map((m) => (
              <Message
                key={m.id}
                from={fromOf[m.kind]}
                name={m.name || "Somebody who left"}
                about={
                  m.kind === TicketMessageKind.NOTE
                    ? `noted for ${!staff ? "your team" : t.resellerId ? "their team" : "the staff"}`
                    : m.kind === TicketMessageKind.STAFF
                      ? "answered"
                      : m.sender
                        ? `by email from ${m.sender}`
                        : undefined
                }
                at={m.at}
                text={m.text}
                links={m.kind !== TicketMessageKind.CUSTOMER}
              >
                <FilesOf files={m.files} leftOut={m.leftOut} />
                <SecretOf message={m} canAnswer={canAnswer} />
                <ByEmail message={m} data={data} canAnswer={canAnswer} onChange={refetch} />
                {canWrite && m.kind === TicketMessageKind.STAFF && m.text && (
                  <p>
                    <Link
                      to="/console/answers/{-$pageId}"
                      params={{ pageId: undefined }}
                      search={{ ticket: t.id, message: m.id }}
                      className="text-fg-muted underline underline-offset-4"
                    >
                      Make it a help page…
                    </Link>
                  </p>
                )}
              </Message>
            ))}
          </Messages>
          {data.helped !== undefined && (
            <p className="text-sm break-words">
              {data.helped ? "It has helped them." : "It has not helped them."}
              {data.helpedWhy && ` They write: “${data.helpedWhy}”`}
            </p>
          )}
          {canAnswer && (
            <>
              {!t.customerId && <WhoseIsIt data={data} onChange={refetch} />}
              <Answer key={t.id} data={data} ticket={t} keep={keep} onDone={refetch} />
              {!staff && <PassOn data={data} ticket={t} canAnswer onDone={refetch} />}
              <Manage data={data} ticket={t} myId={myId} onDone={refetch} />
            </>
          )}
          {!canAnswer && !staff && (
            <PassOn data={data} ticket={t} canAnswer={false} onDone={refetch} />
          )}
        </div>
        <aside aria-label="Who asks" className="min-w-0">
          <Beside
            ticket={t}
            canLook={canLook}
            canBill={canBill}
            beforeLook={() => keep.current()}
          />
        </aside>
      </div>
    </div>
  );
}

/** Something secret that came with a message: it is read with a click, which the audit log has. */
function SecretOf({ message: m, canAnswer }: { message: TicketMessage; canAnswer: boolean }) {
  const desk = createClient(DeskService, useTransport());
  const [secret, setSecret] = useState<string>();
  const { busy, error, run } = useAction(async () => undefined);
  if (!m.hadSecret) return null;
  if (!m.secretThere) {
    return <p className="text-fg-muted">Something secret came with it. It is erased.</p>;
  }
  return (
    <div className="flex flex-col items-start gap-2">
      <p className="text-fg-muted">
        Something secret came with it. It is erased when the ticket is closed.
      </p>
      {secret !== undefined && (
        <p className="w-full rounded-md border border-line bg-canvas p-3 font-mono whitespace-pre-wrap break-all">
          {secret}
        </p>
      )}
      {canAnswer && (
        <Button
          size="sm"
          busy={busy !== ""}
          onClick={() =>
            secret !== undefined
              ? setSecret(undefined)
              : void run("secret", async () => {
                  setSecret((await desk.readTicketSecret({ messageId: m.id })).secret);
                })
          }
        >
          {secret === undefined ? "Show it, which the log notes" : "Hide it"}
        </Button>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function Whose({ ticket: t }: { ticket: Ticket }) {
  return (
    <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
      {t.customerId ? (
        <Link
          to="/console/customers/$customerId"
          params={{ customerId: t.customerId }}
          className="break-words underline underline-offset-4"
        >
          {whoOf(t)}
        </Link>
      ) : (
        <span className="break-words">{whoOf(t)}</span>
      )}
      {t.projectId ? (
        <Link
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: t.projectId, section: undefined }}
          className="break-words underline underline-offset-4"
        >
          The project {t.about}
        </Link>
      ) : (
        t.about && <span className="break-words">{t.about}</span>
      )}
    </p>
  );
}

/** The tickets before and after this one. */
function Before({ data }: { data: ReadTicketResponse }) {
  const all = [
    ...(data.follows ? [{ ...data.follows, what: "It goes on from" }] : []),
    ...data.followedBy.map((f) => ({ ...f, what: "It goes on in" })),
    ...(data.passedFrom
      ? [{ ...data.passedFrom, what: "It is about something that a customer of theirs asked:" }]
      : []),
  ];
  if (all.length === 0) return null;
  return (
    <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
      {all.map((f) => (
        <span key={f.id}>
          {f.what}{" "}
          <Link
            to="/console/support/$ticketId"
            params={{ ticketId: f.id }}
            className="underline underline-offset-4"
          >
            {f.number}
          </Link>
        </span>
      ))}
    </p>
  );
}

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

function Answer({
  data,
  ticket: t,
  keep,
  onDone,
}: {
  data: ReadTicketResponse;
  ticket: Ticket;
  /** Gets what keeps the answer now. */
  keep: RefObject<() => Promise<void>>;
  onDone: () => Promise<unknown>;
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
  const [notes, setNotes] = useState(false);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  const { last: kept, keep: keepNow } = useKept(desk, t.id, text, data.draft);
  useEffect(() => {
    keep.current = keepNow;
  }, [keep, keepNow]);
  const noteFor = `A note for ${staff ? "the staff" : "your team"}`;
  const writing = text.trim() !== "";
  const since = data.messages.slice(data.messages.findIndex((m) => m.id === seen) + 1);
  const news = writing ? since.findLast((m) => !m.mine) : undefined;
  if (newest && newest.id !== seen && !news) setSeen(newest.id);
  const problems = data.people.filter((p) => p.problem);
  const reached = data.people.filter((p) => !p.problem);

  async function run(what: string, action: () => Promise<unknown>) {
    if (busy) return;
    setBusy(what);
    setError(undefined);
    try {
      await action();
      await queries.invalidateQueries({ refetchType: "none" });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await onDone();
      setBusy("");
    }
  }
  const send = (close: boolean) =>
    run(close ? "close" : "answer", async () => {
      await desk.answerTicket({ id: t.id, text, seenId: seen, close, fileIds: added.ids });
      kept.current = "";
      setText("");
      added.clear();
    });
  return (
    <Card title={notes ? noteFor : "Your answer"}>
      <div className="flex flex-col gap-4">
        {data.drafts.map((d) => (
          <Notice key={d.name} tone="warning">
            {d.name} has begun an answer, on {formatTime(d.at)}.
          </Notice>
        ))}
        {notes ? (
          <form
            aria-label={noteFor}
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void run("note", async () => {
                await desk.noteTicket({ id: t.id, text: note });
                setNote("");
                setNotes(false);
              });
            }}
            className="flex flex-col gap-3 rounded-lg border border-warning bg-warning-soft p-4"
          >
            <TextArea
              label={
                staff
                  ? "Only the staff read this"
                  : "Only your team and your host’s staff read this"
              }
              required
              rows={4}
              maxLength={20_000}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
            <div className="flex flex-wrap gap-3">
              <Button type="submit" busy={busy === "note"}>
                Keep the note
              </Button>
              <Button onClick={() => setNotes(false)}>Cancel</Button>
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
                reached.length > 0
                  ? `To ${reached.map((p) => p.name || p.email).join(", ")}`
                  : "Text"
              }
              hint={
                data.emails
                  ? reached.some((p) => p.outside)
                    ? "They get it by email."
                    : "They get it by email, and find it in their panel."
                  : "They find it in their panel. There is no relay for emails, so they do not hear of it."
              }
              required
              rows={8}
              maxLength={20_000}
              value={text}
              onChange={(e) => setText(e.target.value)}
              onPaste={added.paste}
            />
            {staff && <Draft ticketId={t.id} text={text} onText={setText} />}
            <PutIn ticketId={t.id} text={text} onText={setText} />
            {staff && <PutPage text={text} onText={setText} />}
            {leftIn(text).length > 0 && (
              <p className="text-sm text-warning-fg">
                Nobody knows what to put in for {leftIn(text).join(" and ")}. Write it yourself.
              </p>
            )}
            <AddFiles added={added} />
            {problems.map((p) => (
              <p key={p.email} className="text-sm break-words text-warning-fg">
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
            <div className="flex flex-wrap gap-3">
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
              <Button onClick={() => setNotes(true)}>Write a note…</Button>
              {t.state === TicketState.CLOSED ? (
                <Button
                  busy={busy === "open"}
                  onClick={() =>
                    void run("open", () => desk.closeTicket({ id: t.id, closed: false }))
                  }
                >
                  Open it again
                </Button>
              ) : (
                <Button
                  busy={busy === "shut"}
                  onClick={() =>
                    void run("shut", () => desk.closeTicket({ id: t.id, closed: true }))
                  }
                >
                  Close it without a word
                </Button>
              )}
            </div>
          </form>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** Who looks after a ticket, what it is about, and its end. */
function Manage({
  data,
  ticket: t,
  myId,
  onDone,
}: {
  data: ReadTicketResponse;
  ticket: Ticket;
  myId: string | undefined;
  onDone: () => Promise<unknown>;
}) {
  const desk = createClient(DeskService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const navigate = useNavigate();
  const { staff } = useSide();
  const members = useQuery(TeamService.method.listMembers, {}, { enabled: staff }).data?.members;
  const takers = staff
    ? (members ?? [])
        .filter((m) => m.role !== "auditor")
        .map((m) => ({ userId: m.user?.id ?? "", name: m.user?.name ?? "" }))
    : data.takers;
  const [asked, setAsked] = useState<"delete" | "join">();
  const others = useBeside(t.id).data?.others ?? [];
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();

  async function run(what: string, action: () => Promise<unknown>, after = onDone) {
    if (busy) return;
    setBusy(what);
    setError(undefined);
    try {
      await stepUp(action);
      await queries.invalidateQueries({ refetchType: "none" });
      await after();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <Card title="This ticket">
      <div className="flex flex-col gap-4">
        <div className="grid items-end gap-4 sm:grid-cols-2">
          <SelectField
            label="Who looks after it"
            disabled={busy !== ""}
            value={t.takenById}
            onChange={(e) =>
              void run("take", () => desk.takeTicket({ id: t.id, userId: e.target.value }))
            }
          >
            <option value="">Nobody</option>
            {t.takenById && !takers.some((p) => p.userId === t.takenById) && (
              <option value={t.takenById}>{t.takenBy}</option>
            )}
            {takers.map((p) => (
              <option key={p.userId} value={p.userId}>
                {p.userId === myId ? `${p.name} (you)` : p.name}
              </option>
            ))}
          </SelectField>
          <SelectField
            label="About"
            disabled={busy !== ""}
            value={t.topic}
            onChange={(e) =>
              void run("topic", () =>
                desk.changeTicket({
                  id: t.id,
                  topic: Number(e.target.value) as TicketTopic,
                  onTop: t.onTop,
                }),
              )
            }
          >
            {topics.map((x) => (
              <option key={x} value={x}>
                {topicLabels[x]}
              </option>
            ))}
          </SelectField>
        </div>
        <div className="flex flex-wrap gap-3">
          {myId && t.takenById !== myId && (
            <Button
              busy={busy === "mine"}
              onClick={() => void run("mine", () => desk.takeTicket({ id: t.id, userId: myId }))}
            >
              Take it
            </Button>
          )}
          <Button
            busy={busy === "top"}
            onClick={() =>
              void run("top", () =>
                desk.changeTicket({ id: t.id, topic: t.topic, onTop: !t.onTop }),
              )
            }
          >
            {t.onTop ? "Not on top any more" : "Put it on top"}
          </Button>
          {!asked && others.length > 0 && (
            <Button onClick={() => setAsked("join")}>Put it into another one…</Button>
          )}
          {!asked && <Button onClick={() => setAsked("delete")}>Delete it…</Button>}
        </div>
        {data.emails && <Writers data={data} onChange={onDone} />}
        {asked === "join" && (
          <Join ticket={t} others={others} onCancel={() => setAsked(undefined)} onDone={onDone} />
        )}
        {asked === "delete" && (
          <Notice tone="warning" title="Delete this ticket?">
            <p>
              It is gone at once, for you and for whoever asked. The audit log keeps its number, and
              nothing that was written.
            </p>
            <div className="mt-3 flex flex-wrap gap-3">
              <Button
                variant="danger"
                busy={busy === "delete"}
                onClick={() =>
                  void run(
                    "delete",
                    () => desk.deleteTicket({ id: t.id }),
                    () => navigate({ to: "/console/support" }),
                  )
                }
              >
                Delete the ticket
              </Button>
              <Button onClick={() => setAsked(undefined)}>Keep it</Button>
            </div>
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** Puts all of a ticket into another one of the same people. */
function Join({
  ticket: t,
  others,
  onDone,
  onCancel,
}: {
  ticket: Ticket;
  others: Ticket[];
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(BesideService, useTransport());
  const navigate = useNavigate();
  const [into, setInto] = useState("");
  const { busy, error, run } = useAction(onDone);
  return (
    <form
      aria-label="Put it into another one"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (!into) return;
        void run(
          "join",
          () => client.joinTickets({ fromId: t.id, intoId: into }),
          () => navigate({ to: "/console/support/$ticketId", params: { ticketId: into } }),
        );
      }}
      className="flex flex-col gap-3 rounded-lg border border-line bg-canvas p-4"
    >
      <p className="text-sm">
        All that was written here goes into the other ticket, in the order in which it was written.
        This number and all links lead there. Whoever takes part in one of them reads both. That
        cannot be undone.
      </p>
      <SelectField label="Into" value={into} onChange={(e) => setInto(e.target.value)}>
        <option value="" disabled>
          Choose…
        </option>
        {others.map((o) => (
          <option key={o.id} value={o.id}>
            {o.number}: {o.subject}
          </option>
        ))}
      </SelectField>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" busy={busy !== ""} disabled={!into}>
          Join them
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
