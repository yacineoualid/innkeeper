// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Database,
  DatabaseEngine,
  type DatabaseGrantSchema,
  DatabasePreset,
  DatabaseService,
  type DatabaseUser,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  EmptyState,
  Field,
  Notice,
  SegmentedControl,
  SelectField,
} from "@innkeeper/ui";
import { Check, Copy, DatabaseIcon, ExternalLink, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import {
  checkDatabaseName,
  connectionUrl,
  databaseRefreshInterval,
  databaseToolLabels,
  describeDatabaseState,
  engineLabels,
  grantsLabel,
  presetLabels,
} from "../../lib/databases.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

type EngineChoice = "mariadb" | "postgresql";

const engineOf: Record<EngineChoice, DatabaseEngine> = {
  mariadb: DatabaseEngine.MARIADB,
  postgresql: DatabaseEngine.POSTGRESQL,
};

const engineOptions = [
  { value: "mariadb" as const, label: "MariaDB" },
  { value: "postgresql" as const, label: "PostgreSQL" },
];

/** A password shown once, with what an app needs to connect. */
interface Credentials {
  user: string;
  password: string;
  engine: DatabaseEngine;
  host: string;
  port: number;
  database?: string;
}

/** A project's databases and their users (ADR-0023). */
export function Databases({
  projectId,
  projectName,
  canManage,
}: {
  projectId: string;
  projectName: string;
  canManage: boolean;
}) {
  const { data, error, isPending, refetch } = useQuery(
    DatabaseService.method.listDatabases,
    { projectId },
    {
      refetchInterval: (query) =>
        databaseRefreshInterval([
          ...(query.state.data?.databases ?? []),
          ...(query.state.data?.users ?? []),
        ]),
    },
  );
  const [shown, setShown] = useState<Credentials>();
  const databases = data?.databases ?? [];
  // Sizes come from the project's server, when it answers (ADR-0022).
  const sizes = useQuery(
    DatabaseService.method.readDatabaseSizes,
    { projectId },
    { enabled: databases.length > 0, retry: false, refetchOnWindowFocus: false },
  );
  const sizeOf = new Map(sizes.data?.sizes.map((s) => [s.databaseId, s.bytes]));
  const users = data?.users ?? [];
  return (
    <Card title="Databases">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {shown && <CredentialsNotice credentials={shown} onDone={() => setShown(undefined)} />}
        {data && databases.length === 0 && (
          <EmptyState icon={<DatabaseIcon size={28} />} title="No databases yet">
            MariaDB suits WordPress and most PHP sites; PostgreSQL suits many apps. Databases live
            on the project's server, reachable from its sites and apps only.
          </EmptyState>
        )}
        {databases.length > 0 && (
          <ul aria-label="Databases" className="divide-y divide-line">
            {databases.map((d) => (
              <DatabaseItem
                key={d.id}
                database={d}
                size={sizeOf.get(d.id)}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
        {canManage && databases.length > 0 && (
          <DatabaseTools
            projectId={projectId}
            engines={[DatabaseEngine.MARIADB, DatabaseEngine.POSTGRESQL].filter((e) =>
              databases.some((d) => d.engine === e),
            )}
          />
        )}
        {users.length > 0 && (
          <div className="flex flex-col gap-2">
            <h3 className="font-medium">Users</h3>
            <ul aria-label="Database users" className="divide-y divide-line">
              {users.map((u) => (
                <UserItem
                  key={u.id}
                  user={u}
                  databases={databases}
                  canManage={canManage}
                  onChange={refetch}
                  onPassword={setShown}
                />
              ))}
            </ul>
          </div>
        )}
        {canManage && (
          <>
            <NewDatabase
              projectId={projectId}
              projectName={projectName}
              onCreated={async (c) => {
                setShown(c);
                await refetch();
              }}
            />
            <NewUser
              projectId={projectId}
              projectName={projectName}
              databases={databases}
              onCreated={async (c) => {
                setShown(c);
                await refetch();
              }}
            />
          </>
        )}
      </div>
    </Card>
  );
}

function CredentialsNotice({
  credentials: c,
  onDone,
}: {
  credentials: Credentials;
  onDone: () => void;
}) {
  const url = connectionUrl(c.engine, c.user, c.password, c.port, c.database);
  return (
    <Notice tone="info">
      <div className="flex flex-col gap-3">
        <p>
          The password of <strong>{c.user}</strong> is shown only now: Innkeeper keeps only what the
          database checks it against. Copy it into the site's settings. You can set a new one later.
        </p>
        <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
          <dt className="text-fg-muted">User</dt>
          <dd className="font-mono text-xs leading-5">{c.user}</dd>
          {c.database && (
            <>
              <dt className="text-fg-muted">Database</dt>
              <dd className="font-mono text-xs leading-5">{c.database}</dd>
            </>
          )}
          <dt className="text-fg-muted">Host</dt>
          <dd className="font-mono text-xs leading-5">
            {c.host}, port {c.port}
          </dd>
        </dl>
        <CopyField label="Password" value={c.password} />
        <CopyField label="Connection URL" value={url} />
        <div>
          <Button onClick={onDone}>Done</Button>
        </div>
      </div>
    </Notice>
  );
}

function CopyField({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    await navigator.clipboard.writeText(value);
    setCopied(true);
  }
  return (
    <div className="flex gap-2">
      <input
        readOnly
        aria-label={label}
        value={value}
        onFocus={(e) => e.target.select()}
        className="min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 py-1 font-mono text-xs text-fg"
      />
      <Button aria-label={`Copy the ${label.toLowerCase()}`} onClick={() => void copy()}>
        {copied ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
        {copied ? "Copied" : "Copy"}
      </Button>
    </div>
  );
}

/**
 * Buttons that open phpMyAdmin or Adminer, signed in to the project's
 * databases of an engine (ADR-0023). The tab opens on the click, before the
 * request, so browsers do not block it; the ticket goes after the URL's #,
 * which browsers do not send to the server.
 */
function DatabaseTools({ projectId, engines }: { projectId: string; engines: DatabaseEngine[] }) {
  const transport = useTransport();
  const [busy, setBusy] = useState<DatabaseEngine>();
  const [error, setError] = useState<string>();
  // Where the tool waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<{ engine: DatabaseEngine; href: string }>();

  async function open(engine: DatabaseEngine) {
    setError(undefined);
    setBlocked(undefined);
    const tab = window.open("", "_blank");
    // The tool's pages get no handle on the panel.
    if (tab) tab.opener = null;
    setBusy(engine);
    try {
      const res = await createClient(DatabaseService, transport).openDatabaseTool({
        projectId,
        engine,
      });
      const href = `${res.url}#${res.ticket}`;
      if (tab) tab.location.href = href;
      else setBlocked({ engine, href });
    } catch (e) {
      tab?.close();
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap gap-2">
        {engines.map((engine) => (
          <Button key={engine} busy={busy === engine} onClick={() => void open(engine)}>
            <ExternalLink aria-hidden size={14} />
            Open {databaseToolLabels[engine]}
          </Button>
        ))}
      </div>
      <p className="text-xs text-fg-muted">
        Each opens in a new tab, signed in as a temporary user with access to the project's
        databases of its engine. The user stops working after an hour.
      </p>
      {blocked && (
        <Notice tone="info">
          Your browser blocked the new tab.{" "}
          <a
            href={blocked.href}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-primary-fg underline underline-offset-2"
            onClick={() => setBlocked(undefined)}
          >
            Open {databaseToolLabels[blocked.engine]}
          </a>{" "}
          within a minute, or try again.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function DatabaseItem({
  database: d,
  size,
  canManage,
  onChange,
}: {
  database: Database;
  /** Its size in bytes, if its server told. */
  size?: bigint;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [removing, setRemoving] = useState(false);
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail } = describeDatabaseState(d);

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(DatabaseService, transport).removeDatabase({ id: d.id }));
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="font-mono text-sm break-all">{d.name}</h4>
          <Badge tone="neutral">{engineLabels[d.engine]}</Badge>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {canManage && !removing && (
          <Button aria-label={`Remove ${d.name}`} onClick={() => setRemoving(true)}>
            Remove
          </Button>
        )}
      </div>
      <p className="text-xs text-fg-muted">
        {detail && `${detail} `}Host <span className="font-mono">{d.host}</span>, port {d.port}.
        {size !== undefined && ` Size ${formatBytes(size)}.`}
      </p>
      {removing && (
        <div className="flex flex-col gap-2 rounded-md border border-line p-3">
          <p className="text-sm">
            Removing <strong>{d.name}</strong> drops it with all its data, and there are no backups
            yet. Its users stay, without access to it.
          </p>
          <Field
            label={`Type ${d.name} to confirm`}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <div className="flex gap-2">
            <Button
              variant="danger"
              busy={busy}
              disabled={typed !== d.name}
              onClick={() => void remove()}
            >
              Remove database
            </Button>
            <Button onClick={() => setRemoving(false)}>Cancel</Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/** Access to each of the project's databases of one engine. */
function GrantFields({
  databases,
  value,
  onChange,
}: {
  databases: Database[];
  value: Record<string, DatabasePreset>;
  onChange: (value: Record<string, DatabasePreset>) => void;
}) {
  if (databases.length === 0) {
    return <p className="text-sm text-fg-muted">No database of this kind yet.</p>;
  }
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {databases.map((d) => (
        <SelectField
          key={d.id}
          label={`Access to ${d.name}`}
          value={String(value[d.id] ?? DatabasePreset.UNSPECIFIED)}
          onChange={(e) => onChange({ ...value, [d.id]: Number(e.target.value) as DatabasePreset })}
        >
          {[
            DatabasePreset.UNSPECIFIED,
            DatabasePreset.ALL,
            DatabasePreset.READ_WRITE,
            DatabasePreset.READ_ONLY,
          ].map((p) => (
            <option key={p} value={String(p)}>
              {presetLabels[p]}
            </option>
          ))}
        </SelectField>
      ))}
    </div>
  );
}

function grantsFrom(
  value: Record<string, DatabasePreset>,
): MessageInitShape<typeof DatabaseGrantSchema>[] {
  return Object.entries(value)
    .filter(([, p]) => p !== DatabasePreset.UNSPECIFIED)
    .map(([databaseId, preset]) => ({ databaseId, preset }));
}

function UserItem({
  user: u,
  databases,
  canManage,
  onChange,
  onPassword,
}: {
  user: DatabaseUser;
  databases: Database[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onPassword: (c: Credentials) => void;
}) {
  const transport = useTransport();
  const client = createClient(DatabaseService, transport);
  const [editing, setEditing] = useState(false);
  const [grants, setGrants] = useState<Record<string, DatabasePreset>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail } = describeDatabaseState(u);
  const sameEngine = databases.filter((d) => d.engine === u.engine);
  const first =
    sameEngine.find((d) => u.grants.some((g) => g.databaseId === d.id)) ?? sameEngine[0];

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

  function edit() {
    setGrants(Object.fromEntries(u.grants.map((g) => [g.databaseId, g.preset])));
    setEditing(true);
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="font-mono text-sm break-all">{u.name}</h4>
          <Badge tone="neutral">{engineLabels[u.engine]}</Badge>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            {!editing && (
              <Button aria-label={`Change the access of ${u.name}`} onClick={edit}>
                Change access
              </Button>
            )}
            <Button
              aria-label={`New password for ${u.name}`}
              disabled={busy}
              onClick={() =>
                void run(async () => {
                  const res = await client.resetDatabasePassword({ userId: u.id });
                  onPassword({
                    user: u.name,
                    password: res.password,
                    engine: u.engine,
                    host: first?.host ?? "",
                    port: first?.port ?? 0,
                    database: first?.name,
                  });
                })
              }
            >
              New password
            </Button>
            <Button
              aria-label={`Remove ${u.name}`}
              busy={busy}
              onClick={() => void run(() => client.removeDatabaseUser({ id: u.id }))}
            >
              Remove
            </Button>
          </div>
        )}
      </div>
      <p className="text-sm">{grantsLabel(u)}</p>
      {detail && <p className="text-xs text-fg-muted">{detail}</p>}
      {editing && (
        <form
          aria-label={`Access of ${u.name}`}
          className="flex flex-col gap-3 rounded-md border border-line p-3"
          onSubmit={async (e: FormEvent) => {
            e.preventDefault();
            const ok = await run(() =>
              client.setDatabaseGrants({ userId: u.id, grants: grantsFrom(grants) }),
            );
            if (ok) setEditing(false);
          }}
        >
          <GrantFields databases={sameEngine} value={grants} onChange={setGrants} />
          <div className="flex gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              Save
            </Button>
            <Button onClick={() => setEditing(false)}>Cancel</Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/** The user name offered with a new database: its own for MariaDB, as on cPanel. */
function defaultUserName(name: string, engine: EngineChoice): string {
  if (name === "") return "";
  return engine === "postgresql" ? `${name.slice(0, 28)}_app` : name;
}

function NewDatabase({
  projectId,
  projectName,
  onCreated,
}: {
  projectId: string;
  projectName: string;
  onCreated: (c: Credentials | undefined) => Promise<unknown>;
}) {
  const transport = useTransport();
  const [engine, setEngine] = useState<EngineChoice>("mariadb");
  const [name, setName] = useState("");
  const [withUser, setWithUser] = useState(true);
  const [chosenUser, setUser] = useState<string>();
  const userName = chosenUser ?? defaultUserName(name.trim(), engine);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const problem =
      checkDatabaseName(wanted, "database") ??
      (withUser ? checkDatabaseName(userName.trim(), "user") : undefined);
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(DatabaseService, transport).createDatabase({
        projectId,
        engine: engineOf[engine],
        name: wanted,
        userName: withUser ? userName.trim() : "",
      });
      setName("");
      setUser(undefined);
      const d = res.database;
      await onCreated(
        res.user && d
          ? {
              user: res.user.name,
              password: res.password,
              engine: d.engine,
              host: d.host,
              port: d.port,
              database: d.name,
            }
          : undefined,
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={create}
      noValidate
      aria-label="New database"
      className="flex flex-col gap-3 border-t border-line pt-4"
    >
      <h3 className="font-medium">New database</h3>
      <SegmentedControl
        legend="Engine"
        name={`new-database-engine-${projectId}`}
        options={engineOptions}
        value={engine}
        onChange={setEngine}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Database name"
          hint={`Its full name is ${projectName}_ and this: 1 to 32 lowercase letters, digits and underscores.`}
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={32}
        />
        {withUser && (
          <Field
            label="User name"
            hint={`${projectName}_ and this. It gets all privileges on the database.`}
            value={userName}
            onChange={(e) => setUser(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            maxLength={32}
          />
        )}
      </div>
      <Checkbox
        label="Also a user with all privileges on it"
        checked={withUser}
        onChange={(e) => setWithUser(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Create database
        </Button>
      </div>
    </form>
  );
}

function NewUser({
  projectId,
  projectName,
  databases,
  onCreated,
}: {
  projectId: string;
  projectName: string;
  databases: Database[];
  onCreated: (c: Credentials) => Promise<unknown>;
}) {
  const transport = useTransport();
  const [engine, setEngine] = useState<EngineChoice>("mariadb");
  const [name, setName] = useState("");
  const [grants, setGrants] = useState<Record<string, DatabasePreset>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const sameEngine = databases.filter((d) => d.engine === engineOf[engine]);

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const problem = checkDatabaseName(wanted, "user");
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const chosen = grantsFrom(grants).filter((g) =>
        sameEngine.some((d) => d.id === g.databaseId),
      );
      const res = await createClient(DatabaseService, transport).createDatabaseUser({
        projectId,
        engine: engineOf[engine],
        name: wanted,
        grants: chosen,
      });
      setName("");
      setGrants({});
      const first = sameEngine.find((d) => d.id === chosen[0]?.databaseId) ?? sameEngine[0];
      await onCreated({
        user: res.user?.name ?? wanted,
        password: res.password,
        engine: engineOf[engine],
        host: first?.host ?? "",
        port: first?.port ?? 0,
        database: first?.name,
      });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={create}
      noValidate
      aria-label="New database user"
      className="flex flex-col gap-3 border-t border-line pt-4"
    >
      <h3 className="font-medium">New user</h3>
      <SegmentedControl
        legend="Engine"
        name={`new-user-engine-${projectId}`}
        options={engineOptions}
        value={engine}
        onChange={setEngine}
      />
      <Field
        label="User name"
        hint={`Its full name is ${projectName}_ and this.`}
        value={name}
        onChange={(e) => setName(e.target.value)}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        maxLength={32}
      />
      <GrantFields databases={sameEngine} value={grants} onChange={setGrants} />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Create user
        </Button>
      </div>
    </form>
  );
}
