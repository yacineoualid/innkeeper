// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  DeskService,
  HostingService,
  type Ticket,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  EmptyState,
  Field,
  Notice,
  SegmentedControl,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { LifeBuoy } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { deskStates, topicLabels, topics } from "../../lib/support.ts";
import { FirstLookLine } from "../ai/FirstLook.tsx";
import { SetAside } from "./SetAside.tsx";
import { Together } from "./Together.tsx";

type Shown = "open" | "mine" | "answered" | "closed" | "all" | "aside" | "resellers";

const filters: Record<Shown, { state: TicketState; mine: boolean; ofResellers?: boolean }> = {
  open: { state: TicketState.OPEN, mine: false },
  mine: { state: TicketState.UNSPECIFIED, mine: true },
  answered: { state: TicketState.ANSWERED, mine: false },
  closed: { state: TicketState.CLOSED, mine: false },
  all: { state: TicketState.UNSPECIFIED, mine: false },
  aside: { state: TicketState.UNSPECIFIED, mine: false },
  resellers: { state: TicketState.UNSPECIFIED, mine: false, ofResellers: true },
};

const nothing: Record<Shown, string> = {
  open: "Nobody waits for you",
  mine: "You look after none",
  answered: "None waits for a customer",
  closed: "None is closed",
  all: "Nobody has asked anything yet",
  aside: "",
  resellers: "Nobody has asked a reseller anything yet",
};

/** What customers have asked, for the staff (ADR-0054), or for the people of a reseller (ADR-0068). */
export function Desk({
  canAnswer,
  writeTo,
}: {
  canAnswer: boolean;
  /** Somebody comes to write to this customer, about this project. */
  writeTo?: { customerId: string; projectId: string };
}) {
  const { resellerId, staff } = useSide();
  const resellers =
    (useInstallation().data?.features.includes(Feature.Resellers) ?? false) && staff;
  const [shown, setShown] = useState<Shown>("open");
  const [topic, setTopic] = useState(TicketTopic.UNSPECIFIED);
  const [words, setWords] = useState("");
  const [text, setText] = useState("");
  const [page, setPage] = useState(0);
  const [writes, setWrites] = useState(!!writeTo && canAnswer);
  // Those that get the same answer, as they were when they were chosen. Undefined: nobody chooses.
  const [chosen, setChosen] = useState<Ticket[]>();
  const counts = useQuery(
    DeskService.method.countTickets,
    { resellerId },
    { refetchInterval: 60_000, retry: false },
  ).data;
  const { data, error, isPending, refetch } = useQuery(
    DeskService.method.listTickets,
    { ...filters[shown], topic, text, page, resellerId },
    { refetchInterval: 30_000, placeholderData: keepPreviousData, enabled: shown !== "aside" },
  );
  const tickets = data?.tickets ?? [];
  const first = <T,>(set: (v: T) => void) => {
    return (v: T) => {
      set(v);
      setPage(0);
    };
  };
  return (
    <div className="flex flex-col gap-6">
      {writes && <Write to={writeTo} onCancel={() => setWrites(false)} />}
      <Card
        title="Tickets"
        description="Those whose site is down at this moment stand first, then whoever waits longest."
        actions={
          canAnswer && (
            <div className="flex flex-wrap gap-3">
              {!chosen && shown !== "aside" && shown !== "resellers" && (
                <Button onClick={() => setChosen([])}>Answer several…</Button>
              )}
              {!writes && <Button onClick={() => setWrites(true)}>Write to a customer…</Button>}
            </div>
          )
        }
      >
        <div className="flex flex-col gap-4">
          <SegmentedControl
            legend="Which tickets"
            hideLegend
            name="tickets"
            value={shown}
            onChange={first(setShown)}
            options={[
              { value: "open", label: counts ? `Waiting (${counts.open})` : "Waiting" },
              { value: "mine", label: "Yours" },
              { value: "answered", label: "Answered" },
              { value: "closed", label: "Closed" },
              { value: "all", label: "All" },
              ...(staff
                ? [
                    {
                      value: "aside" as const,
                      label: counts?.aside ? `Set aside (${counts.aside})` : "Set aside",
                    },
                  ]
                : []),
              ...(resellers ? [{ value: "resellers" as const, label: "With resellers" }] : []),
            ]}
          />
          {shown === "aside" ? (
            <SetAside canAnswer={canAnswer} />
          ) : (
            <>
              <form
                aria-label="Find a ticket"
                onSubmit={(e) => {
                  e.preventDefault();
                  first(setText)(words);
                }}
                className="grid items-end gap-3 sm:grid-cols-[1fr_1fr_auto]"
              >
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
                <Button type="submit">Find</Button>
              </form>
              {shown === "resellers" && (
                <p className="text-sm text-fg-muted">
                  What the customers of resellers ask, the resellers answer. You read it, and nobody
                  waits for you here.
                </p>
              )}
              {chosen && shown !== "resellers" && (
                <Together tickets={chosen} onDone={refetch} onCancel={() => setChosen(undefined)} />
              )}
              {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
              {isPending && <p className="text-fg-muted">Loading…</p>}
              {data && tickets.length === 0 && (
                <EmptyState
                  icon={<LifeBuoy size={28} />}
                  title={text || topic || page > 0 ? "Nothing fits" : nothing[shown]}
                >
                  What customers ask in their panel shows here.
                </EmptyState>
              )}
              {tickets.length > 0 && (
                <ul aria-label="Tickets" className="divide-y divide-line">
                  {tickets.map((t) => (
                    <Item
                      key={t.id}
                      ticket={t}
                      chosen={
                        t.resellerId === resellerId ? chosen?.some((c) => c.id === t.id) : undefined
                      }
                      onChoose={(yes) =>
                        setChosen((all = []) => [
                          ...all.filter((c) => c.id !== t.id),
                          ...(yes ? [t] : []),
                        ])
                      }
                    />
                  ))}
                </ul>
              )}
              {(page > 0 || data?.more) && (
                <div className="flex flex-wrap gap-3">
                  <Button disabled={page === 0} onClick={() => setPage(page - 1)}>
                    Earlier in the list
                  </Button>
                  <Button disabled={!data?.more} onClick={() => setPage(page + 1)}>
                    Further in the list
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </Card>
    </div>
  );
}

function Item({
  ticket: t,
  chosen,
  onChoose,
}: {
  ticket: Ticket;
  /** Undefined while nobody chooses. */
  chosen: boolean | undefined;
  onChoose: (chosen: boolean) => void;
}) {
  const { staff } = useSide();
  const state = deskState(t, staff);
  return (
    <li className="flex flex-col gap-1 py-3 text-sm">
      {chosen !== undefined && (
        <Checkbox label={t.number} checked={chosen} onChange={(e) => onChoose(e.target.checked)} />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Link
          to="/console/support/$ticketId"
          params={{ ticketId: t.id }}
          className="font-medium break-words underline-offset-4 hover:underline"
        >
          {t.subject}
        </Link>
        {t.down && <Badge tone="danger">A site is down now</Badge>}
        {t.onTop && <Badge tone="info">On top</Badge>}
        {t.unsure && <Badge tone="warning">Not sure who wrote</Badge>}
        <Badge tone={state.tone}>{state.label}</Badge>
      </div>
      <FirstLookLine ticket={t} />
      <p className="break-words text-fg-muted">
        {[
          whoOf(t),
          topicLabels[t.topic],
          t.about,
          t.state === TicketState.OPEN ? `waits since ${formatTime(t.since)}` : formatTime(t.since),
          staff && t.resellerName && `with ${t.resellerName}`,
          t.takenBy && `${t.takenBy} looks after it`,
        ]
          .filter(Boolean)
          .join(", ")}
      </p>
    </li>
  );
}

/** For whom a ticket waits: what a reseller answers does not wait for the staff. */
export function deskState(t: Ticket, staff: boolean) {
  const state = deskStates[t.state];
  if (!staff || t.resellerId === "" || t.state !== TicketState.OPEN) return state;
  return { label: "Waits for the reseller", tone: "neutral" as const };
}

/** Whose a ticket is, in short. */
export function whoOf(t: Ticket): string {
  if (t.askedBy && t.customerName && t.askedBy !== t.customerName) {
    return `${t.askedBy} of ${t.customerName}`;
  }
  return t.askedBy || t.customerName || t.sender || "Nobody knows who";
}

/** Begins a ticket for a customer, such as after a call. */
function Write({
  to,
  onCancel,
}: {
  to?: { customerId: string; projectId: string };
  onCancel: () => void;
}) {
  const client = createClient(DeskService, useTransport());
  const queries = useQueryClient();
  const navigate = useNavigate();
  const { resellerId } = useSide();
  // To those of a reseller, the reseller writes.
  const customers = (
    useQuery(CustomerService.method.listCustomers, { resellerId }).data?.customers ?? []
  ).filter((c) => c.resellerId === "" || c.resellerId === resellerId);
  const accounts =
    useQuery(HostingService.method.listAccounts, { resellerId }).data?.accounts ?? [];
  const [customerId, setCustomerId] = useState(to?.customerId ?? "");
  const [projectId, setProjectId] = useState(to?.projectId ?? "");
  const [topic, setTopic] = useState(to ? TicketTopic.OTHER : TicketTopic.TROUBLE);
  const [subject, setSubject] = useState("");
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const projects = accounts.filter((a) => customerId && a.customerId === customerId);

  async function write(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!customerId) return setError("Choose a customer.");
    setBusy(true);
    setError(undefined);
    try {
      const { id } = await client.writeTicket({ customerId, projectId, topic, subject, text });
      await queries.invalidateQueries({ refetchType: "none" });
      await navigate({ to: "/console/support/$ticketId", params: { ticketId: id } });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Card
      title="Write to a customer"
      description="Their owners get it by email, and find it in their panel."
    >
      <form aria-label="Write to a customer" onSubmit={write} className="flex flex-col gap-4">
        <div className="grid items-start gap-4 sm:grid-cols-3">
          <SelectField
            label="Customer"
            value={customerId}
            onChange={(e) => {
              setCustomerId(e.target.value);
              setProjectId("");
            }}
          >
            <option value="" disabled>
              Choose…
            </option>
            {customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <SelectField
            label="Project"
            disabled={projects.length === 0}
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
          >
            <option value="">None of them</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
          <SelectField
            label="About"
            value={topic}
            onChange={(e) => setTopic(Number(e.target.value) as TicketTopic)}
          >
            {topics.map((t) => (
              <option key={t} value={t}>
                {topicLabels[t]}
              </option>
            ))}
          </SelectField>
        </div>
        <Field
          label="Subject"
          required
          maxLength={150}
          autoComplete="off"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
        />
        <TextArea
          label="Text"
          required
          rows={6}
          maxLength={20_000}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-3">
          <Button type="submit" variant="primary" busy={busy}>
            Send it
          </Button>
          <Button disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </form>
    </Card>
  );
}
