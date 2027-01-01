// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { createConnectQueryKey, useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Backup,
  type BackupDatabase,
  BackupService,
  RestoreItemSchema,
  type Site,
  SiteKind,
} from "@innkeeper/api";
import { Button, Checkbox, Dialog, DialogClose, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { usable } from "../../../lib/backups.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { databasesOf, filesOf, whichNight } from "../../../lib/glance.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { SectionLink } from "../ProjectNav.tsx";

/**
 * Puts a site back to how it was in one of the copies of its project: its files and its databases, in the place of
 * what is there. It says first what is lost by it, and what is not.
 */
export function GoBack({
  site,
  backups,
  first,
  ask,
  onBegun,
  children,
}: {
  site: Site;
  backups: Backup[];
  /** The copy that is chosen as it opens. */
  first: Backup;
  /** What whoever does it for somebody else should think of first. */
  ask?: string;
  /** It goes on by itself from there. Without this, the page of the backups opens, which says how far it is. */
  onBegun?: (to: Backup) => void | Promise<void>;
  /** The button that opens it. */
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [id, setId] = useState(first.id);
  // Which databases are the site's, once somebody has said otherwise.
  const [said, setSaid] = useState<ReadonlySet<string>>();
  const transport = useTransport();
  const queries = useQueryClient();
  const navigate = useNavigate();
  const { data } = useQuery(
    BackupService.method.listBackupDatabases,
    { backupId: id },
    { enabled: open && site.kind !== SiteKind.STATIC, retry: false },
  );
  const all = (data?.databases ?? []).filter((d) => d.exists);
  const chosen = said ? all.filter((d) => said.has(key(d))) : databasesOf(site, all);
  const files = filesOf(site);
  const waits = site.kind !== SiteKind.STATIC && !data && !error;

  async function go() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(BackupService, transport).restoreBackup({
        backupId: id,
        inPlace: true,
        items: [
          create(RestoreItemSchema, { item: { case: "file", value: files } }),
          ...chosen.map(({ engine, name }) =>
            create(RestoreItemSchema, { item: { case: "database", value: { engine, name } } }),
          ),
        ],
      });
      const to = backups.find((b) => b.id === id) ?? first;
      // Whoever shows how far it is asks at once, and not in a minute.
      void queries.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BackupService.method.listBackups,
          input: { accountId: site.projectId },
          cardinality: undefined,
        }),
      });
      if (onBegun) {
        await onBegun(to);
        setOpen(false);
        setBusy(false);
        return;
      }
      // There it says how far it is.
      void navigate({ to: projectPath, params: sectionParams(site.projectId, "backups") });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Dialog
      title={`Take ${site.name} back to an earlier day?`}
      description="The site gets its files and its database as they were then. What came in since, such as orders, comments and changed pages, is gone from it."
      open={open}
      onOpenChange={(now) => !busy && setOpen(now)}
      trigger={children}
      footer={
        <>
          <DialogClose asChild>
            <Button disabled={busy}>Cancel</Button>
          </DialogClose>
          <Button variant="danger" busy={busy} disabled={waits} onClick={() => void go()}>
            Go back
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <SelectField
          label="To how it was"
          value={id}
          disabled={busy}
          onChange={(e) => {
            setId(e.target.value);
            setSaid(undefined);
          }}
        >
          {backups
            .filter((b) => usable(b) && b.startedAt)
            .map((b) => (
              <option key={b.id} value={b.id}>
                {whichNight(b).replace(/^./, (c) => c.toUpperCase())}
              </option>
            ))}
        </SelectField>
        {all.length > 0 && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1.5 font-medium">Its database</legend>
            {all.map((d) => (
              <Checkbox
                key={key(d)}
                label={d.name}
                checked={chosen.includes(d)}
                disabled={busy}
                onChange={(e) => {
                  const next = new Set(chosen.map(key));
                  if (e.target.checked) next.add(key(d));
                  else next.delete(key(d));
                  setSaid(next);
                }}
              />
            ))}
          </fieldset>
        )}
        {all.length > 0 && chosen.length === 0 && (
          <Notice tone="warning">
            Without its database, only the files go back. Pages and orders stay as they are now.
          </Notice>
        )}
        {ask && <Notice tone="warning">{ask}</Notice>}
        <p>
          How it is now is kept for 7 days, so you can come back from there. The files are those in{" "}
          <span className="font-mono text-xs [overflow-wrap:anywhere]">{files}</span>. For single
          ones, or a mailbox,{" "}
          <SectionLink projectId={site.projectId} section="backups">
            look into the copies
          </SectionLink>
          .
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Dialog>
  );
}

const key = (d: BackupDatabase) => `${d.engine} ${d.name}`;
