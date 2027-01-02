// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DeskService,
  type ReadTicketResponse,
  type Ticket,
  type TicketMessage,
  TicketMessageKind,
  TicketState,
} from "@innkeeper/api";
import { Badge, Button, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Ellipsis } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { inWords } from "../../lib/format.ts";
import { atWhen } from "../../lib/glance.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { topicLabels } from "../../lib/support.ts";
import { deskState } from "../../lib/tickets.ts";
import { FirstLookLine, OtherTopic, Summary } from "../ai/FirstLook.tsx";
import { useAction } from "../domains/useAction.ts";
import { Answer } from "./Answer.tsx";
import { useListAgain } from "./again.ts";
import { Beside, WhoInShort } from "./Beside.tsx";
import { ByEmail, WhoseIsIt } from "./ByEmail.tsx";
import { FilesOf, filesWait } from "./Files.tsx";
import { Found } from "./Found.tsx";
import { type From, Message, Messages } from "./Messages.tsx";
import { PassOn } from "./PassOn.tsx";
import { ThisTicket } from "./ThisTicket.tsx";

const fromOf: Record<TicketMessageKind, From> = {
  [TicketMessageKind.UNSPECIFIED]: "them",
  [TicketMessageKind.CUSTOMER]: "them",
  [TicketMessageKind.STAFF]: "me",
  [TicketMessageKind.NOTE]: "note",
};

/** From so many on, those in between are behind a button: the first and the last ones say what it is about. */
const many = 8;
const lastOnes = 4;

/**
 * One conversation, for those who answer it, and for the staff who read what a reseller answers. Who asks stands
 * beside it, or below it where there is no room.
 */
export function DeskTicket({
  id,
  myId,
  alone = false,
  onSent,
}: {
  id: string;
  myId: string | undefined;
  /** It has the page for itself, as on a phone. */
  alone?: boolean;
  /** An answer is sent. */
  onSent: (ticket: Ticket) => Promise<unknown>;
}) {
  const { staff, can } = useSide();
  // Keeps the answer that somebody has begun.
  const keep = useRef(async () => {});
  const desk = createClient(DeskService, useTransport());
  const [manages, setManages] = useState(false);
  const [whole, setWhole] = useState(false);
  const { data, error, refetch, isFetchedAfterMount } = useQuery(
    DeskService.method.readTicket,
    { id },
    {
      refetchInterval: (q) => (filesWait(q.state.data?.messages) ? 5000 : 15_000),
      staleTime: 0,
    },
  );
  const listAgain = useListAgain();
  const again = () => Promise.all([refetch(), listAgain()]);
  const taking = useAction(again);
  const back = alone && (
    <p className="text-sm font-medium text-primary-fg underline underline-offset-4">
      <Link to="/console/support">Tickets</Link>
    </p>
  );
  if (error) {
    return (
      <div className="flex flex-col gap-4">
        {back}
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </div>
    );
  }
  // What is there from before has no draft that was kept since.
  if (!data?.ticket || !isFetchedAfterMount) return <p className="text-fg-muted">Loading…</p>;
  const t = data.ticket;
  const state = deskState(t, staff);
  // Two who answer know nothing of each other.
  const canAnswer = can(Permission.SupportAnswer) && (!staff || t.resellerId === "");
  const Title = alone ? "h1" : "h2";
  const all = data.messages;
  const between = all.length >= many && !whole ? all.length - 1 - lastOnes : 0;
  const shown = between > 0 ? [...all.slice(0, 1), ...all.slice(-lastOnes)] : all;
  const mine = !!myId && t.takenById === myId;
  return (
    <div className="grid items-start gap-4.5 @4xl:grid-cols-[minmax(0,1fr)_15.5rem]">
      <section
        aria-label="The conversation"
        className="flex min-w-0 flex-col rounded-xl border border-line bg-surface"
      >
        <header className="flex flex-col gap-2 border-b border-line px-5 py-4">
          {back}
          <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
            <div className="min-w-0 flex-[1_1_16rem]">
              <div className="flex flex-wrap items-center gap-2">
                <Title className="text-xl font-semibold [overflow-wrap:anywhere]">
                  {t.subject}
                </Title>
                {/* What waits is lit in the list, and here it says so by its answer. */}
                {(state.tone !== "lamp" || alone) && <Badge tone={state.tone}>{state.label}</Badge>}
                {t.onTop && <Badge tone="info">On top</Badge>}
              </div>
              <p className="mt-0.5 text-sm [overflow-wrap:anywhere] text-fg-muted">
                {[t.number, topicLabels[t.topic].replace(/^./, (c) => c.toLowerCase())]
                  .filter(Boolean)
                  .join(", ")}
                {t.createdAt && `, asked ${atWhen(timestampDate(t.createdAt))}`}.{" "}
                {t.takenById
                  ? mine
                    ? "You look after it."
                    : `${t.takenBy} looks after it.`
                  : t.state === TicketState.OPEN && "Nobody looks after it yet."}
              </p>
            </div>
            {canAnswer && (
              <div className="flex gap-2">
                {myId && (
                  <Button
                    busy={taking.busy !== ""}
                    onClick={() =>
                      void taking.run("take", () =>
                        desk.takeTicket({ id: t.id, userId: mine ? "" : myId }),
                      )
                    }
                  >
                    {mine ? "Give it back" : "Take it"}
                  </Button>
                )}
                <Button aria-label="More about this ticket" onClick={() => setManages(true)}>
                  <Ellipsis aria-hidden size={18} />
                </Button>
              </div>
            )}
          </div>
          {taking.error && <Notice tone="danger">{taking.error}</Notice>}
          <Before data={data} />
          <div className="text-sm empty:hidden">
            <FirstLookLine ticket={t} />
          </div>
          {canAnswer && (
            <OtherTopic
              ticket={t}
              onTopic={async (topic) => {
                await desk.changeTicket({ id: t.id, topic, onTop: t.onTop });
                await again();
              }}
            />
          )}
        </header>
        <div className="flex flex-col gap-5 px-5 py-5">
          {staff && t.resellerId !== "" && (
            <Notice tone="info">
              {t.resellerName} looks after this customer, and answers here. Write to them if
              something is to change.
            </Notice>
          )}
          {canAnswer && staff && <Summary ticketId={t.id} messages={all.length} />}
          <Messages>
            {shown.map((m, i) => (
              <WithBetween
                key={m.id}
                button={
                  between > 0 &&
                  i === 1 && (
                    <Button onClick={() => setWhole(true)}>
                      Show the {inWords(between).toLowerCase()} in between
                    </Button>
                  )
                }
              >
                <Message
                  from={fromOf[m.kind]}
                  name={m.name || "Somebody who left"}
                  about={aboutOf(m, t, staff)}
                  at={m.at}
                  text={m.text}
                  links={m.kind !== TicketMessageKind.CUSTOMER}
                >
                  <FilesOf files={m.files} leftOut={m.leftOut} />
                  <SecretOf message={m} canAnswer={canAnswer} />
                  <ByEmail message={m} data={data} canAnswer={canAnswer} onChange={again} />
                  {can(Permission.AnswersManage) &&
                    m.kind === TicketMessageKind.STAFF &&
                    m.text && (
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
              </WithBetween>
            ))}
          </Messages>
          {data.helped !== undefined && (
            <p className="text-sm [overflow-wrap:anywhere]">
              {data.helped ? "It has helped them." : "It has not helped them."}
              {data.helpedWhy && ` They write: “${data.helpedWhy}”`}
            </p>
          )}
          <Found ticket={t} canAnswer={canAnswer} onChange={again} />
          {alone && <WhoInShort ticket={t} />}
          {canAnswer && !t.customerId && <WhoseIsIt data={data} onChange={again} />}
        </div>
        {canAnswer && (
          <div className="border-t border-line px-5 py-4">
            <Answer
              key={t.id}
              data={data}
              ticket={t}
              keep={keep}
              onDone={again}
              onSent={() => onSent(t)}
            />
          </div>
        )}
        {!staff && (
          <div className="border-t border-line px-5 py-4 empty:hidden">
            <PassOn data={data} ticket={t} canAnswer={canAnswer} onDone={again} />
          </div>
        )}
      </section>
      <aside aria-label="Who asks" className="flex min-w-0 flex-col gap-4.5">
        <Beside ticket={t} beforeLook={() => keep.current()} />
      </aside>
      {canAnswer && (
        <ThisTicket
          data={data}
          ticket={t}
          myId={myId}
          open={manages}
          onClose={() => setManages(false)}
          onDone={again}
        />
      )}
    </div>
  );
}

/** A button for what is left out, as an entry of its own before the one after it. */
function WithBetween({ button, children }: { button: ReactNode; children: ReactNode }) {
  return (
    <>
      {button && <li>{button}</li>}
      {children}
    </>
  );
}

function aboutOf(m: TicketMessage, t: Ticket, staff: boolean): string | undefined {
  switch (m.kind) {
    case TicketMessageKind.NOTE:
      return `noted for ${!staff ? "your team" : t.resellerId ? "their team" : "the staff"}`;
    case TicketMessageKind.STAFF:
      return "answered";
    default:
      return m.sender ? `by email from ${m.sender}` : undefined;
  }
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
          <Link to="/console/support/$ticketId" params={{ ticketId: f.id }} className={textLink}>
            {f.number}
          </Link>
        </span>
      ))}
    </p>
  );
}
