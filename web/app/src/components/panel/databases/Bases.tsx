// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type Account,
  type Database,
  DatabaseService,
  DatabaseState,
  type DatabaseUser,
  SiteService,
} from "@innkeeper/api";
import {
  Aside,
  Badge,
  Button,
  Card,
  Columns,
  Notice,
  PageHead,
  Thing,
  Things,
  textLink,
  thingLink,
} from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { DatabaseIcon, Plus } from "lucide-react";
import { useState } from "react";
import {
  databaseRefreshInterval,
  databaseToolLabels,
  describeDatabaseState,
  engineLabels,
  mayDoIn,
} from "../../../lib/databases.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { inWords, some } from "../../../lib/format.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import type { Adding } from "../../../lib/windows.ts";
import { AddWindow } from "../add/AddWindow.tsx";
import { WhichTab } from "../apps/WhichTab.tsx";
import { type Credentials, CredentialsNotice } from "./Credentials.tsx";
import { NewUser } from "./NewUser.tsx";
import { OneDatabase } from "./OneDatabase.tsx";
import { OneUser } from "./OneUser.tsx";
import { useTool } from "./useTool.ts";

/** What stands in the address behind a name: each engine has its own names. */
const engineAt = (d: Database) => engineLabels[d.engine].toLowerCase();

/**
 * A project's databases, which site uses which, and their users (ADR-0023 and ADR-0082). item is the name of the one
 * that is open.
 */
export function Bases({
  project,
  canManage,
  item,
  part,
}: {
  project: Account;
  canManage: boolean;
  item?: string;
  part?: string;
}) {
  const projectId = project.id;
  const navigate = useNavigate();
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
  const databases = data?.databases ?? [];
  const users = data?.users ?? [];
  // The project's server says how large they are, and which sites have them in their settings (ADR-0022).
  const asked = { enabled: databases.length > 0, retry: false, refetchOnWindowFocus: false };
  const sizes = useQuery(DatabaseService.method.readDatabaseSizes, { projectId }, asked).data;
  const sizeOf = new Map(sizes?.sizes.map((s) => [s.databaseId, s.bytes]));
  const uses = useQuery(DatabaseService.method.findDatabaseUses, { projectId }, asked).data?.uses;
  const sites = useQuery(SiteService.method.listSites, { projectId }, asked).data?.sites;
  const sitesWith = (d: Database) => {
    if (!uses || !sites) return undefined;
    const ids = uses.find((u) => u.databaseId === d.id)?.siteIds ?? [];
    return sites.filter((s) => ids.includes(s.id));
  };
  const [adding, setAdding] = useState<Adding>();
  const [addsUser, setAddsUser] = useState(false);
  const [made, setMade] = useState<Credentials>();
  const tool = useTool(projectId);
  const [openUser, setOpenUser] = useState<string>();
  const open = (d?: Database) =>
    void navigate({
      to: projectPath,
      params: {
        ...sectionParams(projectId, "databases"),
        item: d?.name,
        part: d && engineAt(d),
      },
      resetScroll: false,
    });
  const database = databases.find((d) => d.name === item && (!part || engineAt(d) === part));
  const user = users.find((u) => u.id === openUser);
  const closeUser = () => {
    setAddsUser(false);
    setMade(undefined);
  };
  return (
    <>
      <PageHead
        title="Apps and databases"
        actions={
          canManage &&
          data && (
            <Button
              variant="primary"
              size="md"
              onClick={() => setAdding({ what: "database", projectId })}
            >
              <Plus aria-hidden size={16} />
              Add a database
            </Button>
          )
        }
      >
        {data && databasesText(databases.length)}
      </PageHead>
      <WhichTab projectId={projectId} current="databases" />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {tool.error && <Notice tone="danger">{tool.error}</Notice>}
      {tool.blocked && (
        <Notice tone="info">
          Your browser blocked the new tab.{" "}
          <a
            href={tool.blocked.href}
            target="_blank"
            rel="noopener noreferrer"
            className={textLink}
            onClick={tool.done}
          >
            Open {databaseToolLabels[tool.blocked.engine]}
          </a>{" "}
          within a minute, or try again.
        </Notice>
      )}
      {data && (
        <Columns
          beside={
            (databases.length > 0 || users.length > 0) && (
              <Users
                users={users}
                canManage={canManage}
                onOpen={(u) => setOpenUser(u.id)}
                onAdd={() => setAddsUser(true)}
              />
            )
          }
        >
          {databases.length === 0 ? (
            <Card title="For sites and apps of your own">
              <p className="text-sm text-fg-muted">
                MariaDB suits WordPress and most sites with PHP, and PostgreSQL many apps. They are
                on this project's server, and only its sites and apps get to them.
              </p>
            </Card>
          ) : (
            <Things label="Databases">
              {databases.map((d) => (
                <Row
                  key={d.id}
                  database={d}
                  size={sizeOf.get(d.id)}
                  sites={sitesWith(d)?.map((s) => s.name)}
                  canManage={canManage}
                  busy={tool.busy === d.id}
                  onOpen={() => open(d)}
                  onOpenTool={() => void tool.open(d.engine, d.id)}
                />
              ))}
            </Things>
          )}
        </Columns>
      )}
      <OneDatabase
        database={database}
        size={database && sizeOf.get(database.id)}
        users={users}
        sites={database && sitesWith(database)}
        canManage={canManage}
        busy={!!database && tool.busy === database.id}
        onOpenTool={() => database && void tool.open(database.engine, database.id)}
        onChange={refetch}
        onClose={() => open()}
      />
      <OneUser
        user={user}
        databases={databases}
        canManage={canManage}
        onChange={refetch}
        onClose={() => setOpenUser(undefined)}
      />
      {canManage && (
        <>
          <AddWindow add={adding} onClose={() => setAdding(undefined)} />
          <Aside
            open={addsUser}
            title="Add a user"
            description="For an app that is to have a way of its own into a database, or may only read."
            onClose={closeUser}
          >
            {made ? (
              <CredentialsNotice credentials={made} onDone={closeUser} />
            ) : (
              <NewUser
                projectId={projectId}
                projectName={project.name}
                databases={databases}
                onCreated={async (c) => {
                  setMade(c);
                  await refetch();
                }}
              />
            )}
          </Aside>
        </>
      )}
    </>
  );
}

function databasesText(n: number): string {
  if (n === 0) return "There is none yet. Apps from our list make their own.";
  return `${inWords(n)}. Apps from our list make their own.`;
}

function Row({
  database: d,
  size,
  sites,
  canManage,
  busy,
  onOpen,
  onOpenTool,
}: {
  database: Database;
  size?: bigint;
  /** The names of those that use it, if their server said so. */
  sites?: string[];
  canManage: boolean;
  busy: boolean;
  onOpen: () => void;
  onOpenTool: () => void;
}) {
  const { label, tone, detail } = describeDatabaseState(d);
  const ready = d.state === DatabaseState.READY;
  return (
    <Thing
      icon={<DatabaseIcon size={20} />}
      quiet
      title={
        <button type="button" className={thingLink} onClick={onOpen}>
          {d.name}
        </button>
      }
      status={!ready && <Badge tone={tone}>{label}</Badge>}
      aside={
        size !== undefined && (
          <span className="block font-semibold tabular-nums sm:text-end">{formatBytes(size)}</span>
        )
      }
      actions={
        canManage &&
        (ready || d.state === DatabaseState.DEGRADED) && (
          <Button busy={busy} onClick={onOpenTool} aria-label={`Look inside: ${d.name}`}>
            Look inside
          </Button>
        )
      }
    >
      {engineLabels[d.engine]}
      {!!sites?.length && `. For ${sites.length === 1 ? "the site" : "the sites"} ${some(sites)}`}
      {detail && <span className="block">{detail}</span>}
    </Thing>
  );
}

function Users({
  users,
  canManage,
  onOpen,
  onAdd,
}: {
  users: DatabaseUser[];
  canManage: boolean;
  onOpen: (u: DatabaseUser) => void;
  onAdd: () => void;
}) {
  return (
    <Card title="Users">
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          Who may do what in them. Each has a password of its own, and is for a site or an app, not
          for people.
        </p>
        {users.length > 0 && (
          <ul aria-label="Database users" className="divide-y divide-line border-y border-line">
            {users.map((u) => {
              const { label, tone } = describeDatabaseState(u);
              return (
                <li key={u.id} className="py-2.5">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <button
                      type="button"
                      onClick={() => onOpen(u)}
                      className="rounded-sm text-start font-semibold [overflow-wrap:anywhere] underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                    >
                      {u.name}
                    </button>
                    {u.state !== DatabaseState.READY && <Badge tone={tone}>{label}</Badge>}
                  </div>
                  <p className="[overflow-wrap:anywhere] text-fg-muted">{mayDoIn(u)}</p>
                </li>
              );
            })}
          </ul>
        )}
        {canManage && (
          <div>
            <Button onClick={onAdd}>Add a user</Button>
          </div>
        )}
      </div>
    </Card>
  );
}
