// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  HelpPageService,
  type HelpPlace,
  HelpService,
  type HelpThing,
  type MyTicket,
  StatusService,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  ChoiceGroup,
  EmptyState,
  Field,
  Notice,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { LifeBuoy } from "lucide-react";
import { type FormEvent, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { myStates, topicLabels, topics } from "../../lib/support.ts";
import { StatusNotices } from "../answers/Status.tsx";
import { AddFiles, Secret, useAddedFiles } from "./Files.tsx";
import { Fitting, helpLanguage } from "./Pages.tsx";
import { Trouble } from "./Trouble.tsx";

/** Asking the host for help, and what one has asked (ADR-0054). */
export function Help() {
  const help = useQuery(HelpService.method.readHelp, {});
  const mine = useQuery(HelpService.method.listMyTickets, {}, { refetchInterval: 60_000 });
  const pages = useQuery(
    HelpPageService.method.listHelpPages,
    { language: helpLanguage() },
    { retry: false },
  ).data?.pages.length;
  const status = useQuery(StatusService.method.readStatus, {}, { retry: false }).data?.url;
  const [asks, setAsks] = useState(false);
  const [about, setAbout] = useState("");
  useAsked(
    "question",
    ({ fill = "" }) => {
      setAbout(fill);
      setAsks(true);
    },
    !!help.data?.offered,
  );
  const error = help.error ?? mine.error;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!help.data || !mine.data) return <p className="text-fg-muted">Loading…</p>;
  const { offered, places, host, address } = help.data;
  const tickets = mine.data.tickets;
  const open = tickets.filter((t) => t.state !== TicketState.CLOSED);
  const closed = tickets.filter((t) => t.state === TicketState.CLOSED);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-2xl font-semibold">Help</h1>
          <p className="text-fg-muted">
            {offered
              ? `${host || "Your host"} answers here, and by email.${address ? ` You can also write to ${address}.` : ""}`
              : `Nobody answers here any more. Write to ${address || "your host"}.`}
          </p>
          <p className="flex flex-wrap gap-x-4">
            {!!pages && (
              <a
                href={`/store/help?language=${helpLanguage()}`}
                className="underline underline-offset-4"
              >
                Look at the help pages
              </a>
            )}
            <Link to="/panel/news" className="underline underline-offset-4">
              News
            </Link>
            {status && (
              <a href={status} className="underline underline-offset-4">
                How the servers are
              </a>
            )}
          </p>
        </div>
        {offered && !asks && (
          <Button variant="primary" onClick={() => setAsks(true)}>
            Ask for help
          </Button>
        )}
      </div>
      {asks && <Ask places={places} about={about} onCancel={() => setAsks(false)} />}
      {tickets.length === 0
        ? !asks && (
            <EmptyState icon={<LifeBuoy size={28} />} title="You have not asked anything yet">
              What you ask and what you are answered shows here.
            </EmptyState>
          )
        : open.length > 0 && (
            <Card title="Your tickets">
              <Tickets label="Your tickets" tickets={open} />
            </Card>
          )}
      {closed.length > 0 && (
        <Card title="Closed">
          <Tickets label="Closed" tickets={closed} />
        </Card>
      )}
    </div>
  );
}

function Tickets({ label, tickets }: { label: string; tickets: MyTicket[] }) {
  return (
    <ul aria-label={label} className="divide-y divide-line">
      {tickets.map((t) => (
        <li key={t.id} className="flex flex-col gap-1 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <Link
              to="/panel/help/$ticketId"
              params={{ ticketId: t.id }}
              className="font-medium break-words underline-offset-4 hover:underline"
            >
              {t.subject}
            </Link>
            <Badge tone={myStates[t.state].tone}>{myStates[t.state].label}</Badge>
          </div>
          <p className="break-words text-fg-muted">
            {[t.about, !t.mine && t.askedBy && `asked by ${t.askedBy}`, formatTime(t.changedAt)]
              .filter(Boolean)
              .join(", ")}
          </p>
        </li>
      ))}
    </ul>
  );
}

type Kind = "project" | "domain" | "bill";

/** What a ticket can be about: the kind in front, as each is another field of the request. */
function Things({ kind, label, things }: { kind: Kind; label: string; things: HelpThing[] }) {
  if (things.length === 0) return null;
  return (
    <optgroup label={label}>
      {things.map((t) => (
        <option key={t.id} value={`${kind} ${t.id}`}>
          {t.name}
        </option>
      ))}
    </optgroup>
  );
}

function Ask({
  places,
  about,
  onCancel,
}: {
  places: HelpPlace[];
  /** What somebody was looking for. */
  about: string;
  onCancel: () => void;
}) {
  const client = createClient(HelpService, useTransport());
  const queries = useQueryClient();
  const navigate = useNavigate();
  const [at, setAt] = useState(0);
  const [topic, setTopic] = useState(TicketTopic.TROUBLE);
  const [thing, setThing] = useState(() => first(places[0]));
  const [subject, setSubject] = useState(about);
  const [text, setText] = useState("");
  const [secret, setSecret] = useState("");
  const added = useAddedFiles();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const place = places[at];
  if (!place) return null;
  const [kind, id = ""] = thing.split(" ") as [Kind | "", string?];
  const guest = place.customerId === "";

  async function ask(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const made = await client.askForHelp({
        customerId: place?.customerId,
        topic,
        subject,
        text,
        projectId: kind === "project" ? id : "",
        domainId: kind === "domain" ? id : "",
        billId: kind === "bill" ? id : "",
        fileIds: added.ids,
        secret,
      });
      await queries.invalidateQueries({ refetchType: "none" });
      await navigate({ to: "/panel/help/$ticketId", params: { ticketId: made.id } });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card title="Ask for help">
      <form aria-label="Ask for help" onSubmit={ask} className="flex flex-col gap-4">
        {places.length > 1 && (
          <SelectField
            label="For"
            value={at}
            onChange={(e) => {
              const to = Number(e.target.value);
              setAt(to);
              setThing(first(places[to]));
            }}
          >
            {places.map((p, i) => (
              <option key={p.customerId || p.projects[0]?.id} value={i}>
                {p.customerId ? p.name : `The project ${p.name}`}
              </option>
            ))}
          </SelectField>
        )}
        <ChoiceGroup
          legend="What is it about?"
          name="topic"
          layout="grid"
          value={topic}
          onChange={setTopic}
          choices={topics.map((t) => ({ value: t, label: topicLabels[t] }))}
        />
        {!guest && (
          <SelectField label="Which" value={thing} onChange={(e) => setThing(e.target.value)}>
            <option value="">Nothing of these</option>
            <Things kind="project" label="Projects" things={place.projects} />
            <Things kind="domain" label="Domains" things={place.domains} />
            <Things kind="bill" label="Bills" things={place.bills} />
          </SelectField>
        )}
        <StatusNotices />
        {kind === "project" && <Trouble key={id} projectId={id} />}
        <Field
          label="In a few words"
          required
          maxLength={150}
          autoComplete="off"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
        />
        <Fitting text={subject} />
        <TextArea
          label="What happened"
          hint="What did you do, what did you expect, and what came instead? A picture of the screen helps: you can paste it here. Write no passwords here."
          required
          rows={8}
          maxLength={20_000}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onPaste={added.paste}
        />
        <AddFiles added={added} />
        <Secret value={secret} onChange={setSecret} />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-3">
          <Button type="submit" variant="primary" busy={busy} disabled={!!added.coming}>
            Send
          </Button>
          <Button disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </form>
    </Card>
  );
}

/** What is chosen to begin with: the project, if there is one alone. */
function first(place: HelpPlace | undefined): string {
  const [one, ...more] = place?.projects ?? [];
  return one && more.length === 0 ? `project ${one.id}` : "";
}
