// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DeskService,
  type ListTicketsRequestSchema,
  type Ticket,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  cx,
  EmptyState,
  Field,
  Notice,
  PageHead,
  SegmentedControl,
  SelectField,
  textLink,
} from "@innkeeper/ui";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { LifeBuoy, Search } from "lucide-react";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { topicLabels, topics } from "../../lib/support.ts";
import { deskState, howManyWait, nextOf, waitsFor } from "../../lib/tickets.ts";
import { useWide } from "../../lib/wide.ts";
import { FirstLookLine } from "../ai/FirstLook.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Together } from "./Together.tsx";
import { WriteTo } from "./WriteTo.tsx";

type Shown = "open" | "mine" | "answered" | "all" | "closed" | "resellers";
type Asks = MessageInitShape<typeof ListTicketsRequestSchema>;

const filters: Record<Shown, { state: TicketState; mine: boolean; ofResellers?: boolean }> = {
  open: { state: TicketState.OPEN, mine: false },
  mine: { state: TicketState.UNSPECIFIED, mine: true },
  answered: { state: TicketState.ANSWERED, mine: false },
  closed: { state: TicketState.CLOSED, mine: false },
  all: { state: TicketState.UNSPECIFIED, mine: false },
  resellers: { state: TicketState.UNSPECIFIED, mine: false, ofResellers: true },
};

const nothing: Record<Shown, string> = {
  open: "Nobody waits for you",
  mine: "You look after none",
  answered: "None waits for a customer",
  closed: "None is closed",
  all: "Nobody has asked anything yet",
  resellers: "Nobody has asked a reseller anything yet",
};

/** Those that wait, as the list has them at first. */
const thatWait = (resellerId: string): Asks => ({
  ...filters.open,
  topic: TicketTopic.UNSPECIFIED,
  text: "",
  page: 0,
  resellerId,
});

/**
 * What customers have asked, for the staff (ADR-0054), or for the people of a reseller (ADR-0068): the list, one
 * conversation, and who asks, beside each other (ADR-0083). On a phone, each has a page.
 */
export function Desk({
  openId,
  writeTo,
  myId,
}: {
  /** The one that is open, by the address. */
  openId?: string;
  /** Somebody comes to write to this customer, about this project. Without a customer, they choose one. */
  writeTo?: { customerId: string; projectId: string };
  myId: string | undefined;
}) {
  const { resellerId, staff, can } = useSide();
  const wide = useWide();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const client = createClient(DeskService, useTransport());
  const sent = useLocation({ select: (l) => l.state.sent });
  const canAnswer = can(Permission.SupportAnswer);
  const [writes, setWrites] = useState(false);
  // Those that get the same answer, as they were when they were chosen. Undefined: nobody chooses.
  const [chosen, setChosen] = useState<Ticket[]>();
  const counts = useQuery(
    DeskService.method.countTickets,
    { resellerId },
    { refetchInterval: 60_000, retry: false },
  ).data;
  const waiting = useQuery(DeskService.method.listTickets, thatWait(resellerId), {
    refetchInterval: 30_000,
  });
  const writing = canAnswer && (writes || !!writeTo);

  // Where there is room, the first one that waits is open. It has its address then: the list goes on moving, and what
  // somebody writes stays with its ticket.
  const first = waiting.data?.tickets[0]?.id;
  const opens = wide && !openId && !writing && !chosen ? first : undefined;
  useEffect(() => {
    if (!opens) return;
    void navigate({
      to: "/console/support/$ticketId",
      params: { ticketId: opens },
      replace: true,
      state: true,
    });
  }, [opens, navigate]);

  async function next(answered: Ticket) {
    const { tickets } = await client.listTickets(thatWait(resellerId));
    await queries.invalidateQueries();
    const to = nextOf(tickets, answered.id, { myId, resellerId });
    await navigate({
      to: "/console/support/$ticketId",
      params: { ticketId: to?.id ?? answered.id },
      state: { sent: { id: answered.id, subject: answered.subject } },
    });
  }
  const conversation = openId && (
    <div className="flex min-w-0 flex-col gap-3">
      {sent && (
        <Notice tone="success">
          {sent.id === openId ? (
            `It is sent. ${counts?.open ? "The others that wait are looked after." : "Nobody else waits."}`
          ) : (
            <>
              Your answer to “{sent.subject}” is sent.{" "}
              <Link
                to="/console/support/$ticketId"
                params={{ ticketId: sent.id }}
                className="font-medium underline underline-offset-4"
              >
                Back to it
              </Link>
            </>
          )}
        </Notice>
      )}
      <DeskTicket key={openId} id={openId} myId={myId} alone={!wide} onSent={next} />
    </div>
  );
  // On a phone it has the page for itself.
  if (conversation && !wide) return <div className="@container">{conversation}</div>;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Tickets"
        actions={
          <>
            {canAnswer && (
              <Button aria-pressed={!!chosen} onClick={() => setChosen(chosen ? undefined : [])}>
                Several at once
              </Button>
            )}
            {(canAnswer || (staff && can(Permission.SettingsManage))) && (
              <Link to="/console/support/settings" className={buttonClasses()}>
                How it works here
              </Link>
            )}
            {canAnswer && (
              <Button variant="primary" onClick={() => setWrites(true)}>
                Write to a customer
              </Button>
            )}
          </>
        }
      >
        {counts && howManyWait(counts.open, waiting.data?.tickets)}
      </PageHead>
      {writing && (
        <WriteTo
          key={writeTo?.customerId}
          to={writeTo?.customerId ? writeTo : undefined}
          onClose={() => {
            setWrites(false);
            if (writeTo) void navigate({ to: "/console/support", replace: true });
          }}
        />
      )}
      <div className="@container">
        <div className="grid items-start gap-4.5 @2xl:grid-cols-[17rem_minmax(0,1fr)]">
          <List
            openId={openId}
            open={counts?.open}
            aside={counts?.aside}
            chosen={chosen}
            setChosen={setChosen}
          />
          {chosen ? (
            <Together
              tickets={chosen}
              onDone={() => queries.invalidateQueries()}
              onCancel={() => setChosen(undefined)}
            />
          ) : (
            conversation ||
            (wide && waiting.data && !first && (
              <EmptyState icon={<LifeBuoy size={28} />} title="Nobody waits for you">
                What customers ask in their panel or by email shows here.
              </EmptyState>
            ))
          )}
        </div>
      </div>
    </div>
  );
}

/** Which tickets there are, by what one looks for. */
function List({
  openId,
  open,
  aside,
  chosen,
  setChosen,
}: {
  openId: string | undefined;
  /** How many wait, and how many emails were set aside. */
  open: number | undefined;
  aside: number | undefined;
  chosen: Ticket[] | undefined;
  setChosen: (next: Ticket[] | undefined) => void;
}) {
  const { resellerId, staff } = useSide();
  const resellers =
    (useInstallation().data?.features.includes(Feature.Resellers) ?? false) && staff;
  const [shown, setShown] = useState<Shown>("open");
  const [topic, setTopic] = useState(TicketTopic.UNSPECIFIED);
  const [words, setWords] = useState("");
  const [text, setText] = useState("");
  const [page, setPage] = useState(0);
  const { data, error, isPending } = useQuery(
    DeskService.method.listTickets,
    { ...filters[shown], topic, text, page, resellerId },
    { refetchInterval: 30_000, placeholderData: keepPreviousData },
  );
  const tickets = data?.tickets ?? [];
  const first = <T,>(set: (v: T) => void) => {
    return (v: T) => {
      set(v);
      setPage(0);
    };
  };
  const show = first(setShown);
  const more: [Shown, string][] = [
    ["all", "All"],
    ["closed", "Closed"],
    ...(resellers ? [["resellers", "With resellers"] as [Shown, string]] : []),
  ];
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <SegmentedControl
        legend="Which tickets"
        hideLegend
        name="tickets"
        value={shown}
        onChange={show}
        options={[
          {
            value: "open",
            label: "Waiting",
            aside: open !== undefined && <span className="tabular-nums">{open}</span>,
          },
          { value: "mine", label: "Yours" },
          { value: "answered", label: "Answered" },
        ]}
      />
      <form
        aria-label="Find a ticket"
        onSubmit={(e) => {
          e.preventDefault();
          first(setText)(words);
          // Whoever looks for one means all of them.
          if (words.trim() && shown !== "resellers") setShown("all");
        }}
        className="flex items-end gap-2"
      >
        <div className="min-w-0 flex-1">
          <Field
            label="A number, or words"
            type="search"
            autoComplete="off"
            maxLength={100}
            value={words}
            onChange={(e) => {
              setWords(e.target.value);
              if (e.target.value === "") first(setText)("");
            }}
          />
        </div>
        <Button type="submit" aria-label="Find" className="min-h-11">
          <Search aria-hidden size={18} />
        </Button>
      </form>
      {shown === "resellers" && (
        <p className="text-sm text-fg-muted">
          What the customers of resellers ask, the resellers answer. You read it, and nobody waits
          for you here.
        </p>
      )}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && tickets.length === 0 && (
        <p className="rounded-xl border border-line bg-surface px-4 py-3.5 text-sm text-fg-muted">
          {text || topic || page > 0 ? "Nothing fits" : nothing[shown]}
        </p>
      )}
      {tickets.length > 0 && (
        <ul aria-label="Tickets" className="flex flex-col gap-2">
          {tickets.map((t) => (
            <Item
              key={t.id}
              ticket={t}
              open={t.id === openId && !chosen}
              chosen={t.resellerId === resellerId ? chosen?.some((c) => c.id === t.id) : undefined}
              onChoose={(yes) =>
                setChosen([...(chosen ?? []).filter((c) => c.id !== t.id), ...(yes ? [t] : [])])
              }
            />
          ))}
        </ul>
      )}
      {(page > 0 || data?.more) && (
        <div className="flex flex-wrap gap-2">
          <Button disabled={page === 0} onClick={() => setPage(page - 1)}>
            Earlier in the list
          </Button>
          <Button disabled={!data?.more} onClick={() => setPage(page + 1)}>
            Further in the list
          </Button>
        </div>
      )}
      <SelectField
        label="About"
        value={topic}
        onChange={(e) => first(setTopic)(Number(e.target.value) as TicketTopic)}
      >
        <option value={TicketTopic.UNSPECIFIED}>Everything</option>
        {topics.map((t) => (
          <option key={t} value={t}>
            {topicLabels[t]}
          </option>
        ))}
      </SelectField>
      <p className="flex flex-wrap gap-x-4 gap-y-2 text-sm">
        {more.map(([k, label]) => (
          <button
            key={k}
            type="button"
            aria-pressed={shown === k}
            onClick={() => show(shown === k ? "open" : k)}
            className={cx(textLink, shown === k && "text-fg no-underline")}
          >
            {label}
          </button>
        ))}
        {staff && (
          <Link to="/console/support/aside" className={textLink}>
            {aside ? `Set aside (${aside})` : "Set aside"}
          </Link>
        )}
      </p>
    </div>
  );
}

/** One of the list. What waits for whoever looks is lit, with for how long. */
function Item({
  ticket: t,
  open,
  chosen,
  onChoose,
}: {
  ticket: Ticket;
  open: boolean;
  /** Undefined while nobody chooses. */
  chosen: boolean | undefined;
  onChoose: (chosen: boolean) => void;
}) {
  const { staff } = useSide();
  const state = deskState(t, staff);
  const waits = state.tone === "lamp";
  const about = [topicLabels[t.topic], t.about].filter(Boolean).join(", ");
  return (
    <li
      className={cx(
        "relative flex gap-3 rounded-xl border px-3.5 py-3 text-sm",
        open
          ? "border-primary-fg bg-primary-soft"
          : "border-line bg-surface hover:border-line-strong",
      )}
    >
      {chosen !== undefined && (
        <input
          type="checkbox"
          aria-label={`Choose ${t.number}: ${t.subject}`}
          checked={chosen}
          onChange={(e) => onChoose(e.target.checked)}
          className="relative z-10 mt-0.5 size-4.5 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
        />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex items-start justify-between gap-2">
          <span className="[overflow-wrap:anywhere] text-fg-muted">
            {t.customerName || t.askedBy || t.sender || "Nobody knows who"}
          </span>
          <Badge tone={state.tone}>
            {waits ? (
              <>
                <span className="sr-only">Waits for </span>
                {waitsFor(t.since)}
              </>
            ) : (
              state.label
            )}
          </Badge>
        </div>
        <Link
          to="/console/support/$ticketId"
          params={{ ticketId: t.id }}
          aria-current={open ? "true" : undefined}
          className="font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-focus"
        >
          {t.subject}
        </Link>
        {t.firstLook ? (
          <FirstLookLine ticket={t} />
        ) : (
          about && <p className="[overflow-wrap:anywhere] text-fg-muted">{about}</p>
        )}
        {(t.down || t.onTop || t.unsure || t.takenBy || (staff && t.resellerName)) && (
          <div className="mt-1 flex flex-wrap items-center gap-1.5 text-fg-muted">
            {t.down && <Badge tone="danger">A site is down now</Badge>}
            {t.onTop && <Badge tone="info">On top</Badge>}
            {t.unsure && <Badge tone="warning">Not sure who wrote</Badge>}
            <span className="[overflow-wrap:anywhere]">
              {[
                t.takenBy && `${t.takenBy} looks after it`,
                staff && t.resellerName && `With ${t.resellerName}`,
              ]
                .filter(Boolean)
                .join(", ")}
            </span>
          </div>
        )}
      </div>
    </li>
  );
}
