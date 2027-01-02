// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BackupService,
  type Database,
  DatabaseService,
  type DatabaseUser,
  type Site,
} from "@innkeeper/api";
import { Aside, Badge, Button, Field, Notice } from "@innkeeper/ui";
import { ExternalLink, Trash2 } from "lucide-react";
import { useState } from "react";
import { usable } from "../../../lib/backups.ts";
import {
  databaseToolLabels,
  describeDatabaseState,
  engineLabels,
  presetLabels,
} from "../../../lib/databases.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { some } from "../../../lib/format.ts";
import { atWhen } from "../../../lib/glance.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { Opens } from "../../Opens.tsx";
import { useStepUp } from "../../StepUp.tsx";
import { Fact, Facts } from "../apps/OneProcess.tsx";

/** A database at the side of the list: what uses it, who gets in, and its end (ADR-0023 and ADR-0082). */
export function OneDatabase({
  database: d,
  onClose,
  ...rest
}: {
  database: Database | undefined;
  size?: bigint;
  users: DatabaseUser[];
  /** The sites that have it in their settings. Not given if their server did not say. */
  sites?: Site[];
  canManage: boolean;
  busy: boolean;
  onOpenTool: () => void;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  if (!d) return null;
  return (
    <Aside open title={d.name} description={engineLabels[d.engine]} onClose={onClose}>
      <Parts key={d.id} database={d} onClose={onClose} {...rest} />
    </Aside>
  );
}

function Parts({
  database: d,
  size,
  users,
  sites,
  canManage,
  busy,
  onOpenTool,
  onChange,
  onClose,
}: {
  database: Database;
  size?: bigint;
  users: DatabaseUser[];
  sites?: Site[];
  canManage: boolean;
  busy: boolean;
  onOpenTool: () => void;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const [removing, setRemoving] = useState(false);
  const { label, tone, detail } = describeDatabaseState(d);
  const who = users.flatMap((u) =>
    u.grants
      .filter((g) => g.databaseId === d.id)
      .map((g) => `${u.name} (${presetLabels[g.preset].toLowerCase()})`),
  );
  return (
    <>
      <div className="flex flex-col gap-3">
        <div>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {detail && <p className="text-fg-muted">{detail}</p>}
        {canManage && (
          <>
            <div>
              <Button
                size="md"
                busy={busy}
                onClick={onOpenTool}
                aria-label={`Look inside: ${d.name}`}
              >
                <ExternalLink aria-hidden size={16} />
                Look inside
              </Button>
            </div>
            <p className="text-xs text-fg-muted">
              {databaseToolLabels[d.engine]} opens in a new tab, for all databases here of this
              kind. The way in stops working after an hour.
            </p>
          </>
        )}
      </div>
      <Facts>
        {sites && (
          <Fact name="Used by">
            {sites.length > 0
              ? some(sites.map((s) => `the site ${s.name}`))
              : "no site that we know of"}
          </Fact>
        )}
        {size !== undefined && <Fact name="Size">{formatBytes(size)}</Fact>}
        <Fact name="Who gets in">{who.length > 0 ? who.join(", ") : "nobody yet"}</Fact>
        <Fact name="Host" mono>
          {d.host}
        </Fact>
        <Fact name="Port">{d.port}</Fact>
      </Facts>
      {canManage && (
        <div className="border-y border-line">
          <Opens
            icon={<Trash2 size={20} />}
            title="Remove it"
            says="With all that is in it"
            danger
            open={removing}
            onToggle={() => setRemoving(!removing)}
          >
            <Remove
              database={d}
              sites={sites}
              onKeep={() => setRemoving(false)}
              onRemoved={async () => {
                await onChange();
                onClose();
              }}
            />
          </Opens>
        </div>
      )}
    </>
  );
}

function Remove({
  database: d,
  sites = [],
  onKeep,
  onRemoved,
}: {
  database: Database;
  sites?: Site[];
  onKeep: () => void;
  onRemoved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(DatabaseService, transport).removeDatabase({ id: d.id }));
      await onRemoved();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col gap-3">
      {sites.length > 0 && (
        <Notice tone="warning">
          {some(sites.map((s) => s.name))} {sites.length === 1 ? "uses" : "use"} it, and{" "}
          {sites.length === 1 ? "stops" : "stop"} working without it.
        </Notice>
      )}
      <p>
        All that is in it goes, and its users lose their way into it. <LastCopy database={d} />
      </p>
      <Field
        label={`Type ${d.name} to confirm`}
        value={typed}
        onChange={(e) => setTyped(e.target.value)}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="danger"
          busy={busy}
          disabled={typed !== d.name}
          onClick={() => void remove()}
        >
          Remove this database
        </Button>
        <Button disabled={busy} onClick={onKeep}>
          Keep it
        </Button>
      </div>
    </div>
  );
}

/** Whether one can have it back, and from when: the newest backup says what is in it. */
function LastCopy({ database: d }: { database: Database }) {
  const backups = useQuery(
    BackupService.method.listBackups,
    { accountId: d.projectId },
    { retry: false },
  ).data?.backups;
  const last = backups?.find(usable);
  const inside = useQuery(
    BackupService.method.listBackupDatabases,
    { backupId: last?.id ?? "" },
    { enabled: !!last, retry: false },
  ).data?.databases;
  if (backups && !last) return "There is no backup of it, so nobody can bring it back.";
  if (!last?.startedAt || !inside) return null;
  const from = `the newest backup, from ${atWhen(timestampDate(last.startedAt))}`;
  return inside.some((x) => x.name === d.name && x.engine === engineLabels[d.engine].toLowerCase())
    ? `It is in ${from}: from there, you can have it back.`
    : `It is not in ${from}. Look into an older one first, if you may need it.`;
}
