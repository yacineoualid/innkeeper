// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type SiteElsewhere,
  type SiteRecord,
  type Zone,
  ZoneService,
  ZoneUse,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SegmentedControl, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Plus } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime } from "../../../lib/format.ts";
import { saveText } from "../../../lib/saveFile.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import {
  changeOf,
  fullName,
  leadsAway,
  newRow,
  put,
  type Row,
  recordProblems,
  rowsOf,
  type ZoneRecord,
} from "../../../lib/zones.ts";
import { inWordsOf, type WordGroup } from "../../../lib/zoneWords.ts";
import { useStepUp } from "../../StepUp.tsx";
import { Unsaved } from "../../Unsaved.tsx";
import { CopyField } from "../CopyField.tsx";
import { LeftOut } from "../LeftOut.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { RecordForm } from "../RecordForm.tsx";
import { RecordTable } from "../RecordTable.tsx";
import { ZoneFileInput } from "../ZoneFile.tsx";
import { ZoneHistory } from "../ZoneHistory.tsx";
import { ZoneTemplates } from "../ZoneTemplates.tsx";

/** From how many records on there is a field to look for some. */
const manyRecords = 12;

/** Asks the registry about a domain once more, which we do each hour by ourselves. */
export function LookAgain({
  zone: z,
  canManage,
  onChange,
}: {
  zone: Zone;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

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

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3">
        {canManage && (
          <Button busy={busy} onClick={() => void look()}>
            Look again
          </Button>
        )}
        <p className="min-w-0 flex-[1_1_12rem] text-xs text-fg-muted">
          {z.lookedAt
            ? `We last asked the registry ${formatTime(z.lookedAt)}, and do so every hour. A change at the registrar can take a day.`
            : "We are about to ask the registry."}
        </p>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** What somebody has to do at the registrar, so that a domain leads here. */
export function LeadIt({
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
  const there = z.foundServers.join(", ");
  return (
    <Card title="Let the domain lead here">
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
        <p>
          Check that all records are below. Then enter these name servers at the registrar, which is
          where the domain was bought, in place of those that are there:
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
            Both name servers are one server, with one address. The registry of .de does not take a
            domain then. Leave its DNS where it is, and enter this server's address there.
          </Notice>
        )}
        {z.use === ZoneUse.NOT_YET && there && (
          <p className="text-fg-muted">
            Now it has <span className="break-all">{there}</span>.
          </p>
        )}
        <LookAgain zone={z} canManage={canManage} onChange={onChange} />
      </div>
    </Card>
  );
}

type View = "words" | "records";
export type ZoneTool = "templates" | "history";

/**
 * What is under a domain, in words or as records (ADR-0082). Changes are collected and saved together, in either of
 * them.
 */
export function Records({
  zone: z,
  records,
  siteRecords,
  mailRecords,
  elsewhere,
  canManage,
  onSaved,
  tool,
  onTool: setTool,
  seen,
}: {
  zone: Zone;
  records: ZoneRecord[];
  siteRecords: SiteRecord[];
  mailRecords: ZoneRecord[];
  elsewhere: SiteElsewhere[];
  canManage: boolean;
  onSaved: () => Promise<unknown>;
  tool?: ZoneTool;
  onTool: (tool?: ZoneTool) => void;
  /** The version that somebody wants to see first among the earlier ones. */
  seen?: number;
}) {
  const transport = useTransport();
  const [view, setView] = useState<View>("words");
  // What the changes are made from: the version that was there when they began.
  const [base, setBase] = useState(z.version);
  const [rows, setRows] = useState<Row[]>(() => rowsOf(records));
  const [form, setForm] = useState<Row | "new">();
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
  const gone = rows.filter((r) => r.removed);

  return (
    <Card
      title="What is under it"
      description={
        view === "words" ? "Each name, and where it leads." : "As other providers show it."
      }
      actions={
        <SegmentedControl
          legend="How it is shown"
          hideLegend
          name="view"
          value={view}
          onChange={setView}
          options={[
            { value: "words", label: "In words" },
            { value: "records", label: "As records" },
          ]}
        />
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
        {view === "words" && (
          <InWords
            groups={inWordsOf(z.name, { rows, siteRecords, mailRecords, elsewhere: away })}
            problems={problems}
            onChange={canManage ? setForm : undefined}
          />
        )}
        {view === "words" && changed > 0 && gone.length > 0 && (
          <p className="text-fg-muted">
            {gone.length === 1 ? "One of them goes" : `${gone.length} of them go`} once you save.
          </p>
        )}
        {view === "records" && (rows.length > manyRecords || looking) && (
          <Field
            label="Find records"
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        )}
        {view === "records" && rows.length > 0 && (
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
        {view === "records" && looking && shown.length + bySites.length + forMail.length === 0 && (
          <p className="text-fg-muted">No record has that.</p>
        )}
        {view === "records" && bySites.length > 0 && (
          <SiteRecords domain={z.name} records={bySites} />
        )}
        {view === "records" && forMail.length > 0 && <RecordsForMail zone={z} records={forMail} />}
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
          {canManage && (
            <>
              <Button onClick={() => setForm("new")}>
                <Plus aria-hidden size={16} />
                Add a line
              </Button>
              <Button onClick={() => setTool("templates")}>Mail at Google or Microsoft…</Button>
            </>
          )}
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
      <Unsaved when={changed > 0}>
        {`What you changed of ${z.name} counts only once you save it.`}
      </Unsaved>
      {form && (
        <RecordForm
          domain={z.name}
          record={form === "new" ? undefined : form.record}
          onRemove={
            form === "new"
              ? undefined
              : () => {
                  setRows((old) =>
                    old.flatMap((r) =>
                      r.key !== form.key ? [r] : r.saved ? [{ ...r, removed: true }] : [],
                    ),
                  );
                  setForm(undefined);
                }
          }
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
          seen={seen}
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

/** Each name and where it leads, for whoever does not know what an A record is. */
function InWords({
  groups,
  problems,
  onChange,
}: {
  groups: WordGroup[];
  problems: Map<string, string>;
  /** Opens the record behind a line. None for those who may only look. */
  onChange?: (row: Row) => void;
}) {
  return groups.map((g) => (
    <div key={g.name} className="flex flex-col">
      <h3 className="text-sm font-semibold text-fg-muted">{g.name}</h3>
      <ul aria-label={g.name} className="divide-y divide-line">
        {g.lines.map((l) => {
          const change = l.row && changeOf(l.row);
          const problem = l.row && problems.get(l.row.key);
          return (
            <li key={l.key} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2.5">
              <span className="min-w-0 flex-[1_1_14rem] [overflow-wrap:anywhere]">
                {l.what}
                {change && (
                  <span className="ms-2">
                    <Badge tone={change === "new" ? "success" : "info"}>
                      {change === "new" ? "New" : "Changed"}
                    </Badge>
                  </span>
                )}
              </span>{" "}
              <span className="flex min-w-0 flex-[1_1_14rem] items-center gap-2.5">
                <ArrowRight aria-hidden size={16} className="shrink-0 text-fg-muted" />
                <span className="sr-only">leads to</span>{" "}
                <span className="line-clamp-2 min-w-0 [overflow-wrap:anywhere]">{l.leads}</span>
              </span>{" "}
              {onChange && l.row ? (
                <button
                  type="button"
                  aria-label={`Change ${l.what}`}
                  className={`w-14 shrink-0 text-end ${textLink} pointer-coarse:min-h-11`}
                  onClick={() => l.row && onChange(l.row)}
                >
                  Change
                </button>
              ) : (
                // The arrows stand below each other.
                onChange && <span className="w-14 max-sm:hidden" />
              )}{" "}
              {problem && (
                <p role="alert" className="w-full text-xs font-medium text-danger-fg">
                  {problem}
                </p>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  ));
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
        We keep these for you: they come and go with the sites' domains, and follow the server's
        address. A record of your own for the same name takes their place.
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
        We keep these for the domains under{" "}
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
          record away, and we lead the name to the site.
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

export function RemoveZone({
  zone: z,
  own,
  onRemoved,
  onBack,
}: {
  zone: Zone;
  /** They have registered it here as well. */
  own: boolean;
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
    <Card title={own ? "Take its DNS away from here" : "Remove the domain"}>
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
        {own && (
          <p className="text-fg-muted">
            It stays yours all the same: you end that under{" "}
            <Link to="/panel/products" className="underline underline-offset-4">
              What you have
            </Link>
            .
          </p>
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
