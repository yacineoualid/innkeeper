// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DnssecState,
  type SiteElsewhere,
  type SiteRecord,
  type Zone,
  ZoneService,
  ZoneUse,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { saveText } from "../../lib/saveFile.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import {
  changeOf,
  describeUse,
  describeZoneState,
  fullName,
  leadsAway,
  newRow,
  put,
  type Row,
  recordProblems,
  rowsOf,
  type ZoneRecord,
} from "../../lib/zones.ts";
import { useStepUp } from "../StepUp.tsx";
import { CopyField } from "./CopyField.tsx";
import { DnssecCard } from "./Dnssec.tsx";
import { LeftOut } from "./Domains.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { RecordForm } from "./RecordForm.tsx";
import { RecordTable } from "./RecordTable.tsx";
import { ZoneFileInput } from "./ZoneFile.tsx";
import { ZoneHistory } from "./ZoneHistory.tsx";
import { ZoneTemplates } from "./ZoneTemplates.tsx";

/** From how many records on there is a field to look for some. */
const manyRecords = 12;

/** A domain with its records (ADR-0036). */
export function ZoneEditor({
  zone: z,
  nameServers,
  oneAddress,
  canManage,
  onChange,
  onBack,
}: {
  zone: Zone;
  nameServers: string[];
  oneAddress: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onBack: () => void;
}) {
  const staff = isStaff(useCurrentUser().data);
  const { data, error, refetch } = useQuery(
    ZoneService.method.getZone,
    { zoneId: z.id },
    // Somebody else may be at work, and sites come and go.
    { refetchInterval: 10_000 },
  );
  const use = describeUse(z.use);
  const state = describeZoneState(z.state);
  const reload = async () => {
    await Promise.all([refetch(), onChange()]);
  };
  const dnssec = <DnssecCard zone={z} canManage={canManage} onChange={reload} />;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <div>
          <Button variant="ghost" onClick={onBack}>
            All domains
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-xl font-semibold break-all">{z.name}</h2>
          <Badge tone={use.tone}>{use.label}</Badge>
          <Badge tone={state.tone}>{state.label}</Badge>
        </div>
        {staff && z.message && <Notice tone="danger">{z.message}</Notice>}
      </div>
      <Use
        zone={z}
        nameServers={nameServers}
        oneAddress={oneAddress}
        canManage={canManage}
        onChange={onChange}
      />
      {/* Before the records, as long as it is in the way of the domain. */}
      {z.dnssec?.state === DnssecState.WRONG && dnssec}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data?.zone && (
        <Records
          // A version that somebody else saved is not mixed into changes that are under way.
          zone={data.zone}
          records={data.records}
          siteRecords={data.siteRecords}
          mailRecords={data.mailRecords}
          elsewhere={data.elsewhere}
          canManage={canManage}
          onSaved={reload}
        />
      )}
      {z.dnssec?.state !== DnssecState.WRONG && dnssec}
      {canManage && <RemoveZone zone={z} onRemoved={onChange} onBack={onBack} />}
    </div>
  );
}

/** Whether the domain leads here, and what to do at the registrar. */
function Use({
  zone: z,
  nameServers,
  oneAddress,
  canManage,
  onChange,
}: {
  zone: Zone;
  nameServers: string[];
  oneAddress: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const used = z.use === ZoneUse.USED;

  async function look() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ZoneService, transport).lookAtZone({ zoneId: z.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const there = z.foundServers.join(", ");
  return (
    <Card title={used ? "This domain leads here" : "Let the domain lead here"}>
      <div className="flex flex-col gap-3">
        {z.use === ZoneUse.NO_LONGER && (
          <Notice tone="warning">
            The domain does not lead here any more.{" "}
            {there ? `Its name servers are ${there} now.` : "The registry does not know it now."}{" "}
            The records below have no effect.
          </Notice>
        )}
        {z.use === ZoneUse.PARTLY && (
          <Notice tone="warning">
            Its name servers are {there}. Some of them are not of this installation, so people get
            answers from here and from there. Take the others away at the registrar.
          </Notice>
        )}
        {!used && (
          <>
            <p>
              Check that all records are below. Then enter these name servers at the registrar,
              which is where the domain was bought, in place of those that are there:
            </p>
            <ul aria-label="Name servers" className="flex max-w-md flex-col gap-2">
              {nameServers.map((n, i) => (
                <li key={n}>
                  <CopyField label={`Name server ${i + 1}`} value={n} />
                </li>
              ))}
            </ul>
            {oneAddress && z.name.endsWith(".de") && (
              <Notice tone="warning">
                Both name servers are one server, with one address. The registry of .de does not
                take a domain then. Leave its DNS where it is, and enter this server's address
                there.
              </Notice>
            )}
            {z.use === ZoneUse.NOT_YET && there && (
              <p className="text-fg-muted">
                Now it has <span className="break-all">{there}</span>.
              </p>
            )}
          </>
        )}
        <div className="flex flex-wrap items-center gap-3">
          {canManage && (
            <Button busy={busy} onClick={() => void look()}>
              Look again
            </Button>
          )}
          <p className="text-xs text-fg-muted">
            {z.lookedAt
              ? `Innkeeper last asked the registry ${formatTime(z.lookedAt)}. It looks every hour. A change at the registrar can take a day.`
              : "Innkeeper is about to ask the registry."}
          </p>
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** The records, with changes that are collected and saved together. */
function Records({
  zone: z,
  records,
  siteRecords,
  mailRecords,
  elsewhere,
  canManage,
  onSaved,
}: {
  zone: Zone;
  records: ZoneRecord[];
  siteRecords: SiteRecord[];
  mailRecords: ZoneRecord[];
  elsewhere: SiteElsewhere[];
  canManage: boolean;
  onSaved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  // What the changes are made from: the version that was there when they began.
  const [base, setBase] = useState(z.version);
  const [rows, setRows] = useState<Row[]>(() => rowsOf(records));
  const [form, setForm] = useState<Row | "new">();
  const [tool, setTool] = useState<"templates" | "history">();
  const [filter, setFilter] = useState("");
  const [leftOut, setLeftOut] = useState<string[]>([]);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const changed = rows.filter((r) => changeOf(r)).length;

  function start(from: ZoneRecord[], version: number) {
    setRows(rowsOf(from));
    setBase(version);
    setError(undefined);
    setLeftOut([]);
  }
  // Somebody else saved, or something was brought back, and nothing here is lost.
  if (z.version !== base && changed === 0) start(records, z.version);

  const kept = rows.filter((r) => !r.removed);
  const wrong = recordProblems(error);
  const problems = new Map(
    kept.flatMap((r, i) => (wrong.has(i) ? [[r.key, wrong.get(i) ?? ""]] : [])),
  );
  const moved =
    z.version !== base || (error instanceof ConnectError && error.code === Code.Aborted);

  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ZoneService, transport).saveRecords({
        zoneId: z.id,
        version: base,
        records: kept.map((r) => r.record),
      });
      // As saved, until the new version is there.
      setRows((old) => rowsOf(old.filter((r) => !r.removed).map((r) => r.record)));
      setLeftOut([]);
      await onSaved();
    } catch (e) {
      setError(e);
      if (e instanceof ConnectError && e.code === Code.Aborted) await onSaved();
    } finally {
      setBusy(false);
    }
  }

  const looking = filter.trim().toLowerCase();
  const found = (r: ZoneRecord) =>
    `${fullName(z.name, r.name)} ${r.type} ${r.data}`.toLowerCase().includes(looking);
  const shown = rows.filter((r) => found(r.record));
  const bySites = siteRecords.flatMap((s) =>
    s.record && found(s.record) ? [{ key: `${s.record.name} ${s.record.type}`, ...s }] : [],
  );
  const forMail = mailRecords.filter(found);
  // A name whose own record is among the changes to go leads here once they are saved.
  const away = elsewhere.filter((e) => rows.some((r) => !r.removed && leadsAway(r.record, e.name)));

  return (
    <Card
      title="Records"
      actions={
        canManage && (
          <Button variant="primary" onClick={() => setForm("new")}>
            <Plus aria-hidden size={16} />
            Add a record
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {rows.length + siteRecords.length + mailRecords.length === 0 && (
          <p className="text-fg-muted">
            There are no records yet, so nothing is found under this domain.
          </p>
        )}
        {away.length > 0 && (
          <Elsewhere
            domain={z.name}
            names={away}
            onLeadHere={
              canManage
                ? (name) =>
                    setRows((old) =>
                      old.flatMap((r) =>
                        !leadsAway(r.record, name) ? [r] : r.saved ? [{ ...r, removed: true }] : [],
                      ),
                    )
                : undefined
            }
          />
        )}
        {(rows.length > manyRecords || looking) && (
          <Field
            label="Find records"
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        )}
        {rows.length > 0 && (
          <RecordTable
            domain={z.name}
            label={`Records of ${z.name}`}
            rows={shown}
            problems={problems}
            actions={
              canManage
                ? (row) => (
                    <RowActions
                      row={row}
                      name={`${row.record.type} ${fullName(z.name, row.record.name)}`}
                      onChange={() => setForm(row)}
                      onRemove={() =>
                        setRows((old) =>
                          old.flatMap((r) =>
                            r.key !== row.key ? [r] : r.saved ? [{ ...r, removed: true }] : [],
                          ),
                        )
                      }
                      onUndo={() =>
                        setRows((old) =>
                          old.map((r) =>
                            r.key === row.key && r.saved
                              ? { key: r.key, record: r.saved, saved: r.saved }
                              : r,
                          ),
                        )
                      }
                    />
                  )
                : undefined
            }
          />
        )}
        {looking && shown.length + bySites.length + forMail.length === 0 && (
          <p className="text-fg-muted">No record has that.</p>
        )}
        {bySites.length > 0 && <SiteRecords domain={z.name} records={bySites} />}
        {forMail.length > 0 && <RecordsForMail zone={z} records={forMail} />}
        {leftOut.length > 0 && <LeftOut lines={leftOut} />}
        {moved && changed > 0 && (
          <Notice
            tone="warning"
            action={<Button onClick={() => start(records, z.version)}>Show the newest</Button>}
          >
            Somebody else changed this domain meanwhile. Your changes cannot be saved: look at the
            newest records, then make them again.
          </Notice>
        )}
        {!!error && !moved && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {changed > 0 && (
          <section
            aria-label="Changes"
            className="sticky bottom-3 z-10 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line-strong bg-raised p-3 shadow-md"
          >
            <p className="font-medium">
              {changed === 1 ? "1 change is" : `${changed} changes are`} not saved yet
            </p>
            <div className="flex flex-wrap gap-2">
              <Button disabled={busy} onClick={() => start(records, z.version)}>
                Drop {changed === 1 ? "it" : "them"}
              </Button>
              <Button variant="primary" busy={busy} disabled={moved} onClick={() => void save()}>
                Save
              </Button>
            </div>
          </section>
        )}
        <div className="flex flex-wrap items-start gap-2 border-t border-line pt-4">
          {canManage && <Button onClick={() => setTool("templates")}>Templates</Button>}
          <Button onClick={() => setTool("history")}>History</Button>
          {canManage && (
            <ZoneFileInput
              projectId={z.projectId}
              domain={z.name}
              onRead={(add, left) => {
                setRows((old) => put(old, add, () => false));
                setLeftOut(left);
              }}
            />
          )}
          <Download zone={z} />
        </div>
      </div>
      {form && (
        <RecordForm
          domain={z.name}
          record={form === "new" ? undefined : form.record}
          onClose={() => setForm(undefined)}
          onDone={(record) => {
            setRows((old) =>
              form === "new"
                ? [...old, newRow(record)]
                : old.map((r) => (r.key === form.key ? { ...r, record } : r)),
            );
            setForm(undefined);
          }}
        />
      )}
      {tool === "templates" && (
        <ZoneTemplates
          domain={z.name}
          rows={rows}
          onUse={(next) => {
            setRows(next);
            setTool(undefined);
          }}
          onClose={() => setTool(undefined)}
        />
      )}
      {tool === "history" && (
        <ZoneHistory
          zone={z}
          records={records}
          canManage={canManage}
          unsaved={changed > 0}
          onClose={() => setTool(undefined)}
          onBack={async () => {
            await onSaved();
            setTool(undefined);
          }}
        />
      )}
    </Card>
  );
}

/** What Innkeeper adds for the sites in the zone. */
function SiteRecords({
  domain,
  records,
}: {
  domain: string;
  records: (SiteRecord & { key: string })[];
}) {
  return (
    <div className="flex flex-col gap-2 border-t border-line pt-4">
      <h3 className="font-medium">Added for sites</h3>
      <p className="text-fg-muted">
        Innkeeper keeps these by itself: they come and go with the sites' domains, and follow the
        server's address. A record of your own for the same name takes their place.
      </p>
      <ul aria-label="Records added for sites" className="flex flex-col divide-y divide-line">
        {records.map((s) => (
          <li key={s.key} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2">
            <span className="break-all">{fullName(domain, s.record?.name ?? "")}</span>
            <span className="font-mono text-xs">
              {s.record?.type} {s.record?.data}
            </span>
            <span className="text-xs text-fg-muted">
              {s.site ? `for the site ${s.site} of ${s.project}` : "for a site of somebody else"}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** What Innkeeper adds for the domains with mail in the zone (ADR-0037). */
function RecordsForMail({ zone: z, records }: { zone: Zone; records: ZoneRecord[] }) {
  return (
    <div className="flex flex-col gap-2 border-t border-line pt-4">
      <h3 className="font-medium">Added for mail</h3>
      <p className="text-fg-muted">
        Innkeeper keeps these by itself for the domains under{" "}
        <SectionLink projectId={z.projectId} section="email">
          Email
        </SectionLink>
        . A record of your own takes the place of the one that is for the same.
      </p>
      <ul aria-label="Records added for mail" className="flex flex-col divide-y divide-line">
        {records.map((r) => (
          <li
            key={`${r.name} ${r.type} ${r.data}`}
            className="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2"
          >
            <span className="break-all">{fullName(z.name, r.name)}</span>
            <span className="font-mono text-xs break-all">
              {r.type} {r.data}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** Sites here whose names a record leads elsewhere, such as to the old provider. */
function Elsewhere({
  domain,
  names,
  onLeadHere,
}: {
  domain: string;
  names: SiteElsewhere[];
  onLeadHere?: (name: string) => void;
}) {
  return (
    <Notice tone="info" title="Some of your sites are here, and their names lead elsewhere">
      <div className="flex flex-col gap-2">
        <p>
          As long as you still move a site, that is right. Once it is ready here, take the old
          record away, and Innkeeper leads the name to the site.
        </p>
        <ul aria-label="Names that lead elsewhere" className="flex flex-col gap-2">
          {names.map((e) => (
            <li key={e.name} className="flex flex-wrap items-center gap-3">
              <span className="break-all">{fullName(domain, e.name)}</span>
              {e.site && <span className="text-xs">the site {e.site}</span>}
              {onLeadHere && (
                <Button
                  aria-label={`Lead ${fullName(domain, e.name)} here`}
                  onClick={() => onLeadHere(e.name)}
                >
                  Lead it here
                </Button>
              )}
            </li>
          ))}
        </ul>
      </div>
    </Notice>
  );
}

function RowActions({
  row,
  name,
  onChange,
  onRemove,
  onUndo,
}: {
  row: Row;
  /** What the buttons are about, such as "A www.example.com". */
  name: string;
  onChange: () => void;
  onRemove: () => void;
  onUndo: () => void;
}) {
  const change = changeOf(row);
  return (
    <div className="flex justify-end gap-1 max-sm:flex-col max-sm:items-end">
      {change && row.saved && (
        <Button variant="ghost" aria-label={`Undo the change of ${name}`} onClick={onUndo}>
          Undo
        </Button>
      )}
      {!row.removed && (
        <>
          <Button variant="ghost" aria-label={`Change ${name}`} onClick={onChange}>
            Change
          </Button>
          <Button variant="ghost" aria-label={`Remove ${name}`} onClick={onRemove}>
            Remove
          </Button>
        </>
      )}
    </div>
  );
}

function Download({ zone: z }: { zone: Zone }) {
  const transport = useTransport();
  const [error, setError] = useState<string>();
  async function download() {
    setError(undefined);
    try {
      const res = await createClient(ZoneService, transport).writeZoneFile({ zoneId: z.id });
      saveText(`${z.name}.zone`, res.file);
    } catch (e) {
      setError(errorMessage(e));
    }
  }
  return (
    <div className="flex flex-col gap-2">
      <Button onClick={() => void download()}>Download as a zone file</Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function RemoveZone({
  zone: z,
  onRemoved,
  onBack,
}: {
  zone: Zone;
  onRemoved: () => Promise<unknown>;
  onBack: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const used = z.use === ZoneUse.USED || z.use === ZoneUse.PARTLY;

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(ZoneService, transport).removeZone({ zoneId: z.id }));
      await onRemoved();
      onBack();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card title="Remove the domain">
      <div className="flex flex-col gap-3">
        {used ? (
          <p>
            <strong className="font-medium">{z.name} leads here.</strong> Once it is removed, nobody
            finds its sites, its mail or anything else under it. Let it lead to another provider
            first, with all its records there, and wait for two days.
          </p>
        ) : (
          <p>Its records and their history go. Sites with this domain stay as they are.</p>
        )}
        {used && z.registrySigned ? (
          <Notice tone="info">
            The registry says that it is signed (DNSSEC). Turn that off first, or nobody finds it
            for days, wherever it leads.
          </Notice>
        ) : asking ? (
          <div className="flex flex-wrap gap-2">
            <Button variant="danger" busy={busy} onClick={() => void remove()}>
              Remove {z.name}
            </Button>
            <Button disabled={busy} onClick={() => setAsking(false)}>
              Keep it
            </Button>
          </div>
        ) : (
          <div>
            <Button onClick={() => setAsking(true)}>Remove…</Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
