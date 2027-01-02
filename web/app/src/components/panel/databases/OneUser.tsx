// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Database,
  type DatabasePreset,
  DatabaseService,
  type DatabaseUser,
} from "@innkeeper/api";
import { Aside, Badge, Button, Notice } from "@innkeeper/ui";
import { KeyRound, ShieldCheck, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import { describeDatabaseState, engineLabels, mayDoIn } from "../../../lib/databases.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { Opens } from "../../Opens.tsx";
import { type Credentials, CredentialsNotice } from "./Credentials.tsx";
import { GrantFields, grantsFrom } from "./NewUser.tsx";

/** A user of the databases, at the side: what they may do, their password, and their end. */
export function OneUser({
  user: u,
  onClose,
  ...rest
}: {
  user: DatabaseUser | undefined;
  databases: Database[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  if (!u) return null;
  return (
    <Aside
      open
      title={u.name}
      description={`A user of ${engineLabels[u.engine]}`}
      onClose={onClose}
    >
      <Parts key={u.id} user={u} onClose={onClose} {...rest} />
    </Aside>
  );
}

type Part = "may" | "password" | "remove";

function Parts({
  user: u,
  databases,
  canManage,
  onChange,
  onClose,
}: {
  user: DatabaseUser;
  databases: Database[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const client = createClient(DatabaseService, useTransport());
  const [open, setOpen] = useState<Part>();
  const [grants, setGrants] = useState<Record<string, DatabasePreset>>(() =>
    Object.fromEntries(u.grants.map((g) => [g.databaseId, g.preset])),
  );
  const [shown, setShown] = useState<Credentials>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail } = describeDatabaseState(u);
  const sameEngine = databases.filter((d) => d.engine === u.engine);
  const toggle = (what: Part) => () => setOpen(open === what ? undefined : what);

  async function run(action: () => Promise<unknown>): Promise<boolean> {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      await onChange();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  const renew = () =>
    run(async () => {
      const first =
        sameEngine.find((d) => u.grants.some((g) => g.databaseId === d.id)) ?? sameEngine[0];
      const res = await client.resetDatabasePassword({ userId: u.id });
      setShown({
        user: u.name,
        password: res.password,
        engine: u.engine,
        host: first?.host ?? "",
        port: first?.port ?? 0,
        database: first?.name,
      });
    });
  return (
    <>
      <div className="flex flex-col gap-3">
        <div>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {detail && <p className="text-fg-muted">{detail}</p>}
        <p>{mayDoIn(u)}</p>
        {error && <Notice tone="danger">{error}</Notice>}
        {shown && <CredentialsNotice credentials={shown} onDone={() => setShown(undefined)} />}
      </div>
      {canManage && (
        <div className="divide-y divide-line border-y border-line">
          <Opens
            icon={<ShieldCheck size={20} />}
            title="What they may do"
            says="In each database of this kind"
            open={open === "may"}
            onToggle={toggle("may")}
          >
            <form
              aria-label={`Access of ${u.name}`}
              className="flex flex-col gap-4"
              onSubmit={async (e: FormEvent) => {
                e.preventDefault();
                const ok = await run(() =>
                  client.setDatabaseGrants({ userId: u.id, grants: grantsFrom(grants) }),
                );
                if (ok) setOpen(undefined);
              }}
            >
              <GrantFields databases={sameEngine} value={grants} onChange={setGrants} />
              <div className="flex gap-2">
                <Button type="submit" variant="primary" busy={busy}>
                  Save
                </Button>
                <Button onClick={() => setOpen(undefined)}>Cancel</Button>
              </div>
            </form>
          </Opens>
          <Opens
            icon={<KeyRound size={20} />}
            title="A new password"
            says="The old one stops working at once"
            open={open === "password"}
            onToggle={toggle("password")}
          >
            <div className="flex flex-col gap-3">
              <p>
                What signs in as {u.name} needs the new one: write it into the settings of the site
                or the app.
              </p>
              <div>
                <Button
                  busy={busy}
                  aria-label={`Make a new password for ${u.name}`}
                  onClick={() => void renew().then((ok) => ok && setOpen(undefined))}
                >
                  Make a new password
                </Button>
              </div>
            </div>
          </Opens>
          <Opens
            icon={<Trash2 size={20} />}
            title="Remove them"
            says="The databases stay"
            danger
            open={open === "remove"}
            onToggle={toggle("remove")}
          >
            <div className="flex flex-col gap-3">
              <p>What signs in as {u.name} gets into no database any more.</p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="danger"
                  busy={busy}
                  onClick={() =>
                    void run(() => client.removeDatabaseUser({ id: u.id })).then(
                      (ok) => ok && onClose(),
                    )
                  }
                >
                  Remove {u.name}
                </Button>
                <Button disabled={busy} onClick={() => setOpen(undefined)}>
                  Keep them
                </Button>
              </div>
            </div>
          </Opens>
        </div>
      )}
    </>
  );
}
