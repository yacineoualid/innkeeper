// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type ChangeRecordsRequestSchema,
  type ChangeRecordsResponse,
  type Record as DnsRecord,
  type ZoneOfProject,
  ZoneService,
} from "@innkeeper/api";
import { Button, Card, ChoiceGroup, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { type Came, forEach } from "../../lib/each.ts";
import { howMany } from "../../lib/resellers.ts";
import { shownData, ttlLabel, writeData } from "../../lib/zones.ts";
import {
  isMissing,
  newDraft,
  type RecordDraft,
  RecordFields,
  TypeField,
} from "../panel/RecordFields.tsx";

type Change = NonNullable<MessageInitShape<typeof ChangeRecordsRequestSchema>["change"]>;
type Kind = "address" | "set" | "add" | "remove";
type Results = Came<ZoneOfProject, ChangeRecordsResponse>[];

/** What somebody enters. All of it stays while they choose what kind of change it is. */
interface Draft {
  kind: Kind;
  from: string;
  to: string;
  record: RecordDraft;
  data: string;
}

const kinds: { value: Kind; label: string; hint: string }[] = [
  {
    value: "address",
    label: "Another address",
    hint: "For a server that moves: wherever the old one stands, also in the texts that say who may send mail (SPF).",
  },
  {
    value: "set",
    label: "Set a record",
    hint: "The only one of its name and type from then on.",
  },
  { value: "add", label: "Add a record", hint: "Beside those that are there." },
  { value: "remove", label: "Take a record out", hint: "All of a name and type, or one of them." },
];

/** The change that was entered, or what is missing. */
function changeOf(d: Draft): Change | string {
  const name = d.record.name.trim() || "@";
  switch (d.kind) {
    case "address":
      if (!d.from.trim() || !d.to.trim()) return "Enter both addresses.";
      return { case: "address", value: { from: d.from, to: d.to } };
    case "remove":
      return { case: "remove", value: { name, type: d.record.type, data: d.data.trim() } };
    default: {
      if (isMissing(d.record)) return "Enter what the record says.";
      const { type, ttl, fields } = d.record;
      return { case: d.kind, value: { name, type, ttl, data: writeData(type, fields) } };
    }
  }
}

const nameHint = (name: string) =>
  name.trim() === "" || name.trim() === "@"
    ? "Such as www. Empty for each domain itself."
    : `The record is for ${name.trim()}.example.com in the domain example.com, and so on.`;

const changes = (r: ChangeRecordsResponse | undefined) => !!r && r.gone.length + r.come.length > 0;

/** Changes one thing in all domains that are chosen: first it says what that is in each, and then does it. */
export function ChangeZones({
  zones,
  from,
  onDone,
}: {
  zones: ZoneOfProject[];
  /** The address by which the list is searched. */
  from: string;
  onDone: () => Promise<unknown>;
}) {
  const client = createClient(ZoneService, useTransport());
  const queries = useQueryClient();
  const [draft, setDraft] = useState<Draft>({
    kind: "address",
    from: "",
    to: "",
    record: newDraft(0),
    data: "",
  });
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState<{ what: string; done: number; of: number }>();
  /** The change that somebody has seen, and what it does in each domain. */
  const [tried, setTried] = useState<{ change: Change; results: Results }>();
  const [done, setDone] = useState<{ results: Results; back: boolean }>();
  const d = { ...draft, from: draft.from || from };

  async function each(
    what: string,
    all: ZoneOfProject[],
    request: (z: ZoneOfProject) => Change,
    look = false,
  ) {
    setBusy({ what, done: 0, of: all.length });
    try {
      return await forEach(
        all,
        (z) => client.changeRecords({ zoneId: z.id, change: request(z), try: look }),
        (n) => setBusy({ what, done: n, of: all.length }),
      );
    } finally {
      setBusy(undefined);
    }
  }
  async function look(event: FormEvent) {
    event.preventDefault();
    const change = changeOf(d);
    if (typeof change === "string") return setError(change);
    setError(undefined);
    setDone(undefined);
    setTried({ change, results: await each("Looking", zones, () => change, true) });
  }
  async function after(results: Results, back: boolean) {
    setTried(undefined);
    setDone({ results, back });
    await queries.invalidateQueries({ refetchType: "none" });
    await onDone();
  }
  const changing = tried?.results.filter((r) => changes(r.value)) ?? [];
  const working = busy && (
    <p role="status">
      {busy.what}: {busy.done} of {busy.of}…
    </p>
  );
  return (
    <Card
      title="Change them"
      description="One change for all domains that you choose above. You see what it does in each before anything changes, and can take it back."
    >
      {tried ? (
        <div className="flex flex-col gap-4">
          <Tried results={tried.results} />
          {working}
          <div className="flex flex-wrap gap-2">
            {changing.length > 0 && (
              <Button
                variant="primary"
                busy={!!busy}
                onClick={async () => {
                  const all = changing.map((r) => r.item);
                  await after(await each("Changing", all, () => tried.change), false);
                }}
              >
                Change {howMany(changing.length, "domain", "domains")}
              </Button>
            )}
            <Button disabled={!!busy} onClick={() => setTried(undefined)}>
              {changing.length > 0 ? "Leave them as they are" : "Back"}
            </Button>
          </div>
        </div>
      ) : (
        <form onSubmit={look} noValidate className="flex flex-col gap-4">
          {done && (
            <Done
              results={done.results}
              back={done.back}
              busy={!!busy}
              onBack={async (all) => {
                const version = new Map(all.map((r) => [r.item.id, r.value?.zone?.version ?? 0]));
                await after(
                  await each(
                    "Taking it back",
                    all.map((r) => r.item),
                    (z) => ({ case: "takeBack", value: version.get(z.id) ?? 0 }),
                  ),
                  true,
                );
              }}
            />
          )}
          <ChoiceGroup
            legend="What changes"
            name="kind"
            layout="grid"
            choices={kinds}
            value={d.kind}
            onChange={(kind) => {
              setError(undefined);
              setDraft({ ...draft, kind });
            }}
          />
          <div className="grid items-start gap-3 sm:grid-cols-2">
            {d.kind === "address" && (
              <>
                <Address
                  label="Old address"
                  value={d.from}
                  onChange={(v) => setDraft({ ...draft, from: v })}
                />
                <Address
                  label="New address"
                  value={d.to}
                  onChange={(v) => setDraft({ ...draft, to: v })}
                />
              </>
            )}
            {(d.kind === "set" || d.kind === "add") && (
              <RecordFields
                draft={d.record}
                onChange={(record) => setDraft({ ...draft, record })}
                missing={error !== undefined}
                nameHint={nameHint}
                asBefore
              />
            )}
            {d.kind === "remove" && (
              <>
                <TypeField
                  type={d.record.type}
                  onChange={(type) =>
                    setDraft({ ...draft, record: { ...newDraft(0), name: d.record.name, type } })
                  }
                />
                <Field
                  label="Name"
                  value={d.record.name}
                  onChange={(e) =>
                    setDraft({ ...draft, record: { ...d.record, name: e.target.value } })
                  }
                  hint={nameHint(d.record.name)}
                  autoCapitalize="none"
                  autoComplete="off"
                  spellCheck={false}
                />
                <Field
                  label="Only the one that says"
                  value={d.data}
                  onChange={(e) => setDraft({ ...draft, data: e.target.value })}
                  hint="As the list of records shows it. Empty for all."
                  autoCapitalize="none"
                  autoComplete="off"
                  spellCheck={false}
                />
              </>
            )}
          </div>
          {error && <Notice tone="danger">{error}</Notice>}
          {working}
          <div>
            <Button type="submit" variant="primary" busy={!!busy} disabled={zones.length === 0}>
              {zones.length === 0
                ? "Choose domains first"
                : `See what changes in ${howMany(zones.length, "domain", "domains")}`}
            </Button>
          </div>
        </form>
      )}
    </Card>
  );
}

function Address({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <Field
      label={label}
      hint="IPv4 or IPv6."
      value={value}
      onChange={(e) => onChange(e.target.value)}
      autoCapitalize="none"
      autoComplete="off"
      spellCheck={false}
    />
  );
}

const line = (r: DnsRecord) => `${r.name} ${r.type} ${shownData(r)}`;

/** Records in words. If only the time changes for which others remember one, that is in it, too. */
function linesOf(records: DnsRecord[], others: DnsRecord[]): string[] {
  const there = new Set(others.map(line));
  return records.map((r) => line(r) + (there.has(line(r)) ? ` (${ttlLabel(r.ttl)})` : ""));
}

/** What a change would do in each domain. */
function Tried({ results }: { results: Results }) {
  const changing = results.filter((r) => changes(r.value));
  const same = results.filter((r) => r.value && !changes(r.value));
  return (
    <>
      {changing.length === 0 && same.length > 0 && (
        <p>Nothing changes: all of them are like that already.</p>
      )}
      {changing.length > 0 && (
        <ul aria-label="What changes" className="divide-y divide-line">
          {changing.map(({ item: z, value: r }) => (
            <li key={z.id} className="flex flex-col gap-1 py-2">
              <p className="font-medium break-all">{z.name}</p>
              <ul className="font-mono text-xs break-all">
                {linesOf(r?.gone ?? [], r?.come ?? []).map((one) => (
                  <li key={one} className="text-danger-fg">
                    <span aria-hidden>− </span>
                    <span className="sr-only">Goes: </span>
                    {one}
                  </li>
                ))}
                {linesOf(r?.come ?? [], r?.gone ?? []).map((one) => (
                  <li key={one} className="text-success-fg">
                    <span aria-hidden>+ </span>
                    <span className="sr-only">Comes: </span>
                    {one}
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
      {changing.length > 0 && same.length > 0 && (
        <p className="text-sm break-words text-fg-muted">
          Nothing changes in {same.map((r) => r.item.name).join(", ")}.
        </p>
      )}
      <Problems results={results} title="It does not fit" />
    </>
  );
}

/** What was done, and the way back. */
function Done({
  results,
  back,
  busy,
  onBack,
}: {
  results: Results;
  back: boolean;
  busy: boolean;
  onBack: (results: Results) => Promise<void>;
}) {
  const changed = results.filter((r) => changes(r.value));
  return (
    <>
      {changed.length > 0 && (
        <Notice tone="success">
          <div className="flex flex-col items-start gap-3">
            <p role="status">
              {back
                ? `All is as before in ${howMany(changed.length, "domain", "domains")}.`
                : `${howMany(changed.length, "domain is", "domains are")} changed. Others can take some time to notice.`}
            </p>
            {!back && (
              <Button busy={busy} onClick={() => void onBack(changed)}>
                Take it back
              </Button>
            )}
          </div>
        </Notice>
      )}
      <Problems results={results} title="This did not work" />
    </>
  );
}

function Problems({ results, title }: { results: Results; title: string }) {
  const bad = results.filter((r) => r.problem !== undefined);
  if (bad.length === 0) return null;
  return (
    <Notice tone="warning" title={title}>
      <ul className="list-disc ps-5">
        {bad.map((r) => (
          <li key={r.item.id} className="break-words">
            {r.item.name}: {r.problem}
          </li>
        ))}
      </ul>
    </Notice>
  );
}
