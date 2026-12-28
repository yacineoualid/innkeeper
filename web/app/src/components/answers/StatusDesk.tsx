// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type DeskEntry, type ReadStatusDeskResponse, StatusEditorService } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { partsOf, statusStates, timesOf } from "../../lib/statusPage.ts";
import { useAction } from "../domains/useAction.ts";
import { FaultForm, SayForm, WorkForm } from "./StatusForms.tsx";
import { StatusPlaceCard } from "./StatusPlace.tsx";

type Open = "fault" | "work" | "settings" | { edit: string } | { say: string };

/** What stands on the status page, for the staff (ADR-0055, decisions 11 to 14). */
export function StatusDesk() {
  const { data, error, refetch } = useQuery(
    StatusEditorService.method.readStatusDesk,
    {},
    { refetchInterval: 30_000 },
  );
  const [open, setOpen] = useState<Open>();
  const close = () => setOpen(undefined);
  const done = async () => {
    close();
    await refetch();
  };
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  if (!data.shown) {
    return (
      <Card
        title="There is no status page"
        description="It says how your servers are: what Innkeeper finds by itself, what you say about it, and work that you plan. Everybody can read it."
      >
        <Settings desk={data} onDone={done} />
      </Card>
    );
  }
  // By the clock that said when things began and ended, and not by the reader's.
  const now = data.now ? timestampDate(data.now) : new Date();
  const begun = (e: DeskEntry) => !e.entry?.beganAt || timestampDate(e.entry.beganAt) <= now;
  const over = (e: DeskEntry) => !!e.entry?.endsAt && timestampDate(e.entry.endsAt) <= now;
  const parts: [string, string, DeskEntry[]][] = [
    [
      "What goes on",
      "Nothing is wrong, as far as Innkeeper knows.",
      data.entries.filter((e) => begun(e) && !over(e)),
    ],
    ["Planned work", "Nothing is planned.", data.entries.filter((e) => !begun(e)).reverse()],
    ["The last 90 days", "There was nothing.", data.entries.filter(over)],
  ];
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="primary" onClick={() => setOpen("fault")}>
          Something is wrong…
        </Button>
        <Button onClick={() => setOpen("work")}>Plan work…</Button>
        <Button onClick={() => setOpen(open === "settings" ? undefined : "settings")}>
          Settings
        </Button>
        <a
          href={data.url}
          target="_blank"
          rel="noopener noreferrer"
          className="text-sm underline underline-offset-4"
        >
          Open the status page
        </a>
      </div>
      {open === "settings" && (
        <Card title="Settings of the status page">
          <Settings desk={data} onDone={done} onCancel={close} />
        </Card>
      )}
      {open === "fault" && <FaultForm desk={data} onDone={done} onCancel={close} />}
      {open === "work" && <WorkForm desk={data} onDone={done} onCancel={close} />}
      {data.place?.problem && (
        <Notice tone="danger" title="The page in the bucket is not right">
          {data.place.leftOut
            ? "Links lead to the page on your server. What is wrong stands below."
            : "Visitors may read there what is not true any more. What is wrong stands below."}
        </Notice>
      )}
      {parts.map(([title, none, entries]) => (
        <Card key={title} title={title}>
          {entries.length === 0 && <p className="text-fg-muted">{none}</p>}
          {entries.length > 0 && (
            <ul aria-label={title} className="divide-y divide-line">
              {entries.map((e) => (
                <li key={e.entry?.id} className="py-4 first:pt-0 last:pb-0">
                  <Entry
                    desk={data}
                    entry={e}
                    begun={begun(e)}
                    over={over(e)}
                    open={open}
                    onOpen={setOpen}
                    onDone={done}
                  />
                </li>
              ))}
            </ul>
          )}
        </Card>
      ))}
      <StatusPlaceCard place={data.place} onDone={refetch} />
    </div>
  );
}

function Entry({
  desk,
  entry: d,
  begun,
  over,
  open,
  onOpen,
  onDone,
}: {
  desk: ReadStatusDeskResponse;
  entry: DeskEntry;
  begun: boolean;
  over: boolean;
  open: Open | undefined;
  onOpen: (open: Open | undefined) => void;
  onDone: () => Promise<unknown>;
}) {
  const client = createClient(StatusEditorService, useTransport());
  const { busy, error, run } = useAction(onDone);
  const [asked, setAsked] = useState(false);
  const e = d.entry;
  if (!e) return null;
  const { id } = e;
  const state = statusStates[e.state];
  const where = e.serverId
    ? (desk.servers.find((s) => s.id === e.serverId)?.hostName ?? "a server that is gone")
    : desk.servers.length > 1
      ? "all servers"
      : "";
  const about = [partsOf(e), where].filter(Boolean).join(" on ");
  const cancel = () => onOpen(undefined);
  if (typeof open === "object" && "edit" in open && open.edit === id) {
    const Form = e.work ? WorkForm : FaultForm;
    return <Form desk={desk} entry={d} onDone={onDone} onCancel={cancel} />;
  }
  const judge = (shown: boolean, falseAlarm: boolean) =>
    run("judge", () => client.judgeFault({ id, shown, falseAlarm }));
  return (
    <div className="flex flex-col gap-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-words">{about}</span>
        <Badge tone={e.work ? "info" : state.tone}>{e.work ? "Work" : state.label}</Badge>
        {d.falseAlarm ? (
          <Badge tone="neutral">A false alarm</Badge>
        ) : (
          !d.shown && <Badge tone="warning">Not on the page</Badge>
        )}
      </div>
      <p className="text-fg-muted">
        {[
          timesOf(e),
          d.found && "found by Innkeeper",
          d.emailedAt
            ? `sent to ${d.emailedCustomers === 1 ? "one customer" : `${d.emailedCustomers} customers`} on ${formatTime(d.emailedAt)}`
            : d.email && !over && "customers hear of it by email a week before",
        ]
          .filter(Boolean)
          .join(", ")}
      </p>
      {e.words.map((w) => (
        <div key={`${w.at?.seconds} ${w.texts[0]?.text}`} className="flex flex-col gap-1">
          <p className="text-fg-muted">{formatTime(w.at)}</p>
          {w.texts.map((t) => (
            <p key={t.language} lang={t.language} className="break-words whitespace-pre-line">
              {t.text}
            </p>
          ))}
        </div>
      ))}
      {typeof open === "object" && "say" in open && open.say === id ? (
        <SayForm id={id} about={about} canEnd={begun && !over} onDone={onDone} onCancel={cancel} />
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button
            size="sm"
            aria-label={`Say something about it…: ${about}`}
            onClick={() => onOpen({ say: id })}
          >
            Say something about it…
          </Button>
          <Button
            size="sm"
            aria-label={`Change it…: ${about}`}
            onClick={() => onOpen({ edit: id })}
          >
            Change it…
          </Button>
          {d.found && !d.shown && !d.falseAlarm && (
            <Button size="sm" busy={busy === "judge"} onClick={() => void judge(true, false)}>
              Put it on the page
            </Button>
          )}
          {d.found && (
            <Button
              size="sm"
              busy={busy === "judge"}
              onClick={() => void judge(true, !d.falseAlarm)}
            >
              {d.falseAlarm ? "It was no false alarm" : "It is a false alarm"}
            </Button>
          )}
          {!d.found && !asked && (
            <Button size="sm" aria-label={`Delete it…: ${about}`} onClick={() => setAsked(true)}>
              Delete it…
            </Button>
          )}
        </div>
      )}
      {asked && (
        <Delete
          told={e.work && !over && !!d.emailedAt}
          busy={busy === "delete"}
          onDelete={(tell) => void run("delete", () => client.deleteStatusEntry({ id, tell }))}
          onKeep={() => setAsked(false)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function Delete({
  told,
  busy,
  onDelete,
  onKeep,
}: {
  /** Whether customers have a letter about it. */
  told: boolean;
  busy: boolean;
  onDelete: (tell: boolean) => void;
  onKeep: () => void;
}) {
  const [tell, setTell] = useState(true);
  return (
    <Notice tone="warning" title="Delete it?">
      <div className="mt-2 flex flex-col gap-3">
        {told && (
          <Checkbox
            label="Tell them by email that it does not take place"
            checked={tell}
            onChange={(e) => setTell(e.target.checked)}
          />
        )}
        <div className="flex flex-wrap gap-3">
          <Button variant="danger" busy={busy} onClick={() => onDelete(told && tell)}>
            Delete it
          </Button>
          <Button onClick={onKeep}>Keep it</Button>
        </div>
      </div>
    </Notice>
  );
}

function Settings({
  desk,
  onDone,
  onCancel,
}: {
  desk: ReadStatusDeskResponse;
  onDone: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const client = createClient(StatusEditorService, useTransport());
  const [byItself, setByItself] = useState(desk.byItself);
  const [names, setNames] = useState(() =>
    Object.fromEntries(desk.servers.map((s) => [s.id, s.name])),
  );
  const { busy, error, run } = useAction(onDone);
  const save = (shown: boolean) =>
    run(shown ? "save" : "away", () => client.saveStatusSettings({ shown, byItself, names }));
  return (
    <form
      aria-label="Settings of the status page"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void save(true);
      }}
      className="flex flex-col gap-5"
    >
      {desk.servers.length > 0 && (
        <fieldset className="flex flex-col gap-4">
          <legend className="mb-2 text-sm font-medium">What your servers are called there</legend>
          <p className="text-sm text-fg-muted">
            {desk.servers.length === 1
              ? "With one server, the page needs no name for it."
              : "Your customers do not know host names, and others need not."}
          </p>
          {desk.servers.map((s, i) => (
            <Field
              key={s.id}
              label={s.hostName}
              hint={desk.servers.length > 1 ? `Empty: “Server ${i + 1}”` : "May be empty."}
              maxLength={40}
              autoComplete="off"
              value={names[s.id] ?? ""}
              onChange={(e) => setNames((all) => ({ ...all, [s.id]: e.target.value }))}
            />
          ))}
        </fieldset>
      )}
      <Checkbox
        label="What Innkeeper finds stands there by itself"
        hint="After five minutes, also at night. Without it, you put each fault on the page yourself."
        checked={byItself}
        onChange={(e) => setByItself(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy === "save"}>
          {desk.shown ? "Save" : "Show a status page"}
        </Button>
        {desk.shown && (
          <Button busy={busy === "away"} onClick={() => void save(false)}>
            Take the page away
          </Button>
        )}
        {onCancel && <Button onClick={onCancel}>Cancel</Button>}
      </div>
    </form>
  );
}
