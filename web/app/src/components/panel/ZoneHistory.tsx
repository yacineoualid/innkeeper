// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Zone, ZoneService, type ZoneVersion } from "@innkeeper/api";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime, sentence } from "../../lib/format.ts";
import { fullName, missingIn, shownData, type ZoneRecord } from "../../lib/zones.ts";

/** The versions of a zone: who saved each, and a way back (ADR-0036, decision 5). */
export function ZoneHistory({
  zone: z,
  records,
  seen,
  canManage,
  unsaved,
  onClose,
  onBack,
}: {
  zone: Zone;
  /** The newest version's. */
  records: ZoneRecord[];
  /** The version that is open as it comes. */
  seen?: number;
  canManage: boolean;
  /** Whether there are changes that nobody saved. */
  unsaved: boolean;
  onClose: () => void;
  /** Runs once a version was brought back. */
  onBack: () => Promise<void>;
}) {
  const { data, error } = useQuery(ZoneService.method.listZoneVersions, { zoneId: z.id });
  const [shown, setShown] = useState<number | undefined>(seen);
  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title="History"
      description="Each time that somebody saved. The last 100 are kept."
    >
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {unsaved && canManage && (
          <Notice tone="info">
            Save or drop your changes first, before you bring an earlier version back.
          </Notice>
        )}
        <ol aria-label="Versions" className="divide-y divide-line">
          {data?.versions.map((v) => (
            <li key={v.number} className="flex flex-col gap-2 py-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p>
                  <span className="font-medium">Version {v.number}</span>{" "}
                  <span className="text-fg-muted">
                    {formatTime(v.createdAt)}
                    {v.by && `, by ${v.by}`}
                  </span>
                </p>
                {v.number === z.version ? (
                  <span className="text-fg-muted">Now</span>
                ) : (
                  <Button
                    aria-label={`Compare version ${v.number}`}
                    aria-expanded={shown === v.number}
                    onClick={() => setShown(shown === v.number ? undefined : v.number)}
                  >
                    Compare
                  </Button>
                )}
              </div>
              <p className="text-xs text-fg-muted">{summary(v)}</p>
              {shown === v.number && (
                <Compare
                  zone={z}
                  version={v.number}
                  records={records}
                  canBringBack={canManage && !unsaved}
                  onBack={onBack}
                />
              )}
            </li>
          ))}
        </ol>
      </div>
    </Dialog>
  );
}

function summary(v: ZoneVersion): string {
  const what = [
    v.of && `brought back version ${v.of}`,
    v.added && `${v.added} added`,
    v.removed && `${v.removed} taken away`,
    v.records === 1 ? "1 record then" : `${v.records} records then`,
  ].filter(Boolean);
  const text = what.join(", ");
  return sentence(text);
}

/** What would change if a version was the newest again. */
function Compare({
  zone: z,
  version,
  records,
  canBringBack,
  onBack,
}: {
  zone: Zone;
  version: number;
  records: ZoneRecord[];
  canBringBack: boolean;
  onBack: () => Promise<void>;
}) {
  const transport = useTransport();
  const { data, error } = useQuery(ZoneService.method.getZoneVersion, {
    zoneId: z.id,
    number: version,
  });
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  const comes = missingIn(records, data.records);
  const goes = missingIn(data.records, records);

  async function bringBack() {
    if (!data) return;
    setBusy(true);
    setFailed(undefined);
    try {
      await createClient(ZoneService, transport).saveRecords({
        zoneId: z.id,
        version: z.version,
        records: data.records,
        of: version,
      });
      await onBack();
    } catch (e) {
      setFailed(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-2 rounded-md bg-canvas p-3">
      {comes.length + goes.length === 0 && <p>It has the same records as now.</p>}
      <Lines label="It has, and the newest does not" domain={z.name} records={comes} />
      <Lines label="The newest has, and it does not" domain={z.name} records={goes} />
      {canBringBack && comes.length + goes.length > 0 && (
        <div>
          <Button variant="primary" busy={busy} onClick={() => void bringBack()}>
            Bring version {version} back
          </Button>
        </div>
      )}
      {failed && <Notice tone="danger">{failed}</Notice>}
    </div>
  );
}

function Lines({
  label,
  domain,
  records,
}: {
  label: string;
  domain: string;
  records: ZoneRecord[];
}) {
  if (records.length === 0) return null;
  return (
    <div>
      <p className="text-xs font-medium">{label}:</p>
      <ul aria-label={label} className="flex flex-col gap-0.5 font-mono text-xs">
        {records.map((r) => (
          <li key={`${r.name} ${r.type} ${r.data}`} className="break-all">
            {fullName(domain, r.name)} {r.type} {shownData(r)}
          </li>
        ))}
      </ul>
    </div>
  );
}
