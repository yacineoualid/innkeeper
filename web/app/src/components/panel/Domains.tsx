// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DnssecState,
  type FindRecordsResponse,
  type Zone,
  ZoneService,
  ZoneUse,
} from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Network, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import {
  atCloudflare,
  describeUse,
  describeZoneState,
  put,
  type Row,
  recordProblems,
  rowsOf,
  zoneRefreshInterval,
} from "../../lib/zones.ts";
import { DomainRefused } from "./DomainRefused.tsx";
import { RecordTable } from "./RecordTable.tsx";
import { RemovedLately } from "./RemovedLately.tsx";
import { ZoneEditor } from "./ZoneEditor.tsx";
import { ZoneFileInput } from "./ZoneFile.tsx";

/** The domains whose DNS is here (ADR-0036). */
export function Domains({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    ZoneService.method.listZones,
    { projectId },
    { refetchInterval: (query) => zoneRefreshInterval(query.state.data?.zones ?? []) },
  );
  const [opened, setOpened] = useState<string>();
  const [adding, setAdding] = useState(false);
  const zones = data?.zones ?? [];
  const zone = zones.find((z) => z.id === opened);
  useAsked(
    "domain",
    ({ which }) => {
      setOpened(zones.find((z) => z.name === which)?.id);
      setAdding(!which);
    },
    !!data,
  );
  if (data && zone) {
    return (
      <ZoneEditor
        key={zone.id}
        zone={zone}
        nameServers={data.nameServers}
        oneAddress={data.oneAddress}
        canManage={canManage}
        onChange={refetch}
        onBack={() => setOpened(undefined)}
      />
    );
  }
  const ready = !!data && data.nameServers.length > 0;
  return (
    <Card
      title="Domains"
      description="The DNS of your domains: where their sites, mail and everything else are. A domain whose DNS stays at another provider needs nothing here."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !ready && (
          <EmptyState icon={<Network size={28} />} title="There are no name servers yet">
            {staff ? (
              <>
                Give this installation's name servers their names in the{" "}
                <Link to="/console/settings" className="underline underline-offset-4">
                  settings
                </Link>
                , under Server identity. Then domains can have their DNS here.
              </>
            ) : (
              "Your host has no name servers, so the DNS of your domains stays where it is."
            )}
          </EmptyState>
        )}
        {ready && zones.length === 0 && !adding && (
          <EmptyState icon={<Network size={28} />} title="No domains yet">
            Add a domain here first, and only then tell its registrar. We look for the records that
            it has now, so that its sites and mail go on.
          </EmptyState>
        )}
        {zones.length > 0 && (
          <ul aria-label="Domains" className="divide-y divide-line">
            {zones.map((z) => (
              <ZoneItem key={z.id} zone={z} staff={staff} onOpen={() => setOpened(z.id)} />
            ))}
          </ul>
        )}
        {zones.length > 1 && canManage && (
          <p className="text-sm">
            <Link
              to={staff ? "/console/domains" : "/panel/dns"}
              className="underline underline-offset-4"
            >
              Change the same in several domains
            </Link>
          </p>
        )}
        {ready && canManage && !adding && (
          <RemovedLately
            removed={data.removed.map((z) => ({
              ...z,
              had: z.records === 1 ? "1 record" : `${z.records} records`,
            }))}
            onPutBack={async (zoneId) => {
              const res = await createClient(ZoneService, transport).putZoneBack({ zoneId });
              await refetch();
              setOpened(res.zone?.id);
            }}
          />
        )}
        {ready &&
          canManage &&
          (adding ? (
            <NewDomain
              projectId={projectId}
              onCancel={() => setAdding(false)}
              onCreated={async (z) => {
                await refetch();
                setAdding(false);
                setOpened(z.id);
              }}
            />
          ) : (
            <div>
              <Button variant="primary" onClick={() => setAdding(true)}>
                <Plus aria-hidden size={16} />
                Add a domain
              </Button>
            </div>
          ))}
      </div>
    </Card>
  );
}

function ZoneItem({ zone: z, staff, onOpen }: { zone: Zone; staff: boolean; onOpen: () => void }) {
  const use = describeUse(z.use);
  const state = describeZoneState(z.state);
  return (
    <li className="flex flex-col gap-1 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{z.name}</h3>
          <Badge tone={use.tone}>{use.label}</Badge>
          {state.tone !== "success" && <Badge tone={state.tone}>{state.label}</Badge>}
          {z.dnssec?.state === DnssecState.WRONG && z.use === ZoneUse.USED && (
            <Badge tone="danger">DNSSEC does not fit</Badge>
          )}
          {z.dnssec?.state === DnssecState.PROTECTED && <Badge tone="success">DNSSEC</Badge>}
        </div>
        <Button aria-label={`Open ${z.name}`} onClick={onOpen}>
          Open
        </Button>
      </div>
      <p className="text-fg-muted">{z.records === 1 ? "1 record" : `${z.records} records`}</p>
      {staff && z.message && <p className="text-danger-fg">{z.message}</p>}
    </li>
  );
}

/**
 * A new domain: first its name, then what it has at its present provider. Whoever
 * forgets a record loses mail (ADR-0036, decision 2).
 */
function NewDomain({
  projectId,
  onCancel,
  onCreated,
}: {
  projectId: string;
  onCancel: () => void;
  onCreated: (z: Zone) => Promise<void>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [found, setFound] = useState<FindRecordsResponse>();
  const [allowed, setAllowed] = useState(false);
  const [rows, setRows] = useState<Row[]>([]);
  const [leftOut, setLeftOut] = useState<string[]>([]);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  async function find(besideOthers: boolean) {
    const domain = name.trim();
    setNameError(domain ? undefined : "Enter a domain, such as example.com.");
    setError(undefined);
    if (!domain) return;
    setBusy(true);
    try {
      const res = await createClient(ZoneService, transport).findRecords({
        projectId,
        domain,
        besideOthers,
      });
      setAllowed(besideOthers);
      setFound(res);
      setRows(rowsOf(res.records));
      setLeftOut(res.leftOut);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }

  async function add(besideOthers: boolean) {
    if (!found) return;
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(ZoneService, transport).createZone({
        projectId,
        name: found.domain,
        records: rows.map((r) => r.record),
        besideOthers,
      });
      if (res.zone) await onCreated(res.zone);
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  if (!found) {
    return (
      <form
        aria-label="New domain"
        noValidate
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void find(false);
        }}
        className="flex flex-col gap-3 border-t border-line pt-4"
      >
        <h3 className="font-medium">Add a domain</h3>
        <Field
          label="Domain"
          value={name}
          onChange={(e) => setName(e.target.value)}
          hint="Such as example.com, without www."
          error={nameError}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          inputMode="url"
        />
        <DomainRefused error={error} busy={busy} onAllow={() => void find(true)} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" busy={busy}>
            {busy ? "Looking for its records…" : "Look for its records"}
          </Button>
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        </div>
      </form>
    );
  }

  const wrong = recordProblems(error);
  const problems = new Map(
    rows.flatMap((r, i) => (wrong.has(i) ? [[r.key, wrong.get(i) ?? ""]] : [])),
  );
  return (
    <section
      aria-label={`Records of ${found.domain}`}
      className="flex flex-col gap-4 border-t border-line pt-4"
    >
      <h3 className="font-medium break-all">Add {found.domain}</h3>
      <Findings found={found} count={found.records.length} />
      {rows.length > 0 && (
        <RecordTable
          domain={found.domain}
          label={`What ${found.domain} will have`}
          rows={rows.map((r) => ({ ...r, saved: r.record }))}
          problems={problems}
          actions={(row) => (
            <Button
              variant="ghost"
              aria-label={`Leave out ${row.record.type} ${row.record.name}`}
              onClick={() => setRows((old) => old.filter((r) => r.key !== row.key))}
            >
              Leave out
            </Button>
          )}
        />
      )}
      {leftOut.length > 0 && <LeftOut lines={leftOut} />}
      <ZoneFileInput
        projectId={projectId}
        domain={found.domain}
        onRead={(records, left) => {
          setRows((old) => put(old, records, () => false).map((r) => ({ ...r, saved: r.record })));
          setLeftOut(left);
        }}
      />
      <DomainRefused error={error} busy={busy} onAllow={() => void add(true)} />
      <div className="flex flex-wrap gap-2">
        <Button variant="primary" busy={busy} onClick={() => void add(allowed)}>
          {rows.length === 0
            ? `Add ${found.domain} without records`
            : `Add ${found.domain} with ${rows.length === 1 ? "1 record" : `${rows.length} records`}`}
        </Button>
        <Button
          disabled={busy}
          onClick={() => {
            setFound(undefined);
            setError(undefined);
          }}
        >
          Back
        </Button>
      </div>
    </section>
  );
}

/** What was found out about a domain before it is added. */
function Findings({ found, count }: { found: FindRecordsResponse; count: number }) {
  const elsewhere = found.nameServers.length > 0 && !found.leadsHere;
  return (
    <>
      {found.nameServers.length === 0 && (
        <p>
          The registry does not know this domain, so it has no records to take over. If it is
          registered already, check how it is written.
        </p>
      )}
      {found.leadsHere && (
        <Notice tone="info">
          This domain leads here already. As soon as you add it, people get the records below.
        </Notice>
      )}
      {elsewhere && (
        <p>
          Its DNS is at <span className="break-all">{found.nameServers.join(", ")}</span> now.{" "}
          {count > 0
            ? "These are the records that we found there. "
            : "We found no records there. "}
          <strong className="font-medium">There may be more</strong>, as nobody can ask for all of
          them: compare them with the list at your present provider, or take over a zone file from
          there. Adding the domain here changes nothing for anybody yet.
        </p>
      )}
      {found.incomplete && (
        <Notice tone="warning">
          Some questions had no answer, so more records may be missing than usual. Go back and look
          again, or take over a zone file.
        </Notice>
      )}
      {atCloudflare(found.nameServers) && (
        <Notice tone="warning" title="Its DNS is at Cloudflare">
          For names with the orange cloud, Cloudflare gives its own addresses in place of your
          server's. These do not work from here. Put in the addresses that Cloudflare's own list
          shows, or take over its zone file.
        </Notice>
      )}
      {found.registrySigned && (
        <Notice tone="warning" title="This domain is signed (DNSSEC)">
          Turn DNSSEC off at your present provider or registrar, and wait for two days, before you
          let the domain lead here. Otherwise large parts of the internet do not find it any more.
        </Notice>
      )}
    </>
  );
}

/** Records that cannot be taken over, with why. */
export function LeftOut({ lines }: { lines: string[] }) {
  return (
    <Notice tone="warning" title={lines.length === 1 ? "Left out" : `${lines.length} left out`}>
      <ul className="flex flex-col gap-1">
        {lines.map((l) => (
          <li key={l} className="break-words">
            {l}
          </li>
        ))}
      </ul>
    </Notice>
  );
}
