// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  ContainerAppService,
  type EnvironmentVariable,
  type Process,
  ProcessKind,
  ProcessService,
  type RegistryLogin,
  SiteService,
} from "@innkeeper/api";
import {
  Aside,
  Button,
  Card,
  Columns,
  cx,
  Notice,
  PageHead,
  Thing,
  Things,
  thingLink,
} from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { Boxes, Clock, Cog, Container, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { useAsked } from "../../../lib/asked.ts";
import { containerRefreshInterval } from "../../../lib/containers.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { processRefreshInterval } from "../../../lib/processes.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import {
  type HowItRuns,
  howItRuns,
  runsText,
  whatIsInContainers,
  whatItRuns,
} from "../../../lib/runs.ts";
import { AddAnApp } from "./AddAnApp.tsx";
import { Environment } from "./Environment.tsx";
import { Jobs } from "./Jobs.tsx";
import { OneContainerApp } from "./OneContainerApp.tsx";
import { OneProcess, type PartOfProcess } from "./OneProcess.tsx";
import { RegistryLogins } from "./RegistryLogins.tsx";
import { WhichTab } from "./WhichTab.tsx";

/** How long after a restart or an update the parts of an app are asked for often. */
const watchTime = 15_000;

/** What stands in the address behind the name of an app in containers: a process can have the same name. */
const inContainers = "containers";

/** Something that runs, in the list. */
interface Row {
  id: string;
  name: string;
  what: string;
  how: HowItRuns;
  /** Its place among the others, but for what has trouble. */
  order: number;
  process?: Process;
}

/**
 * All that runs in a project besides its websites: its own apps, workers and jobs, and apps in containers (ADR-0025,
 * ADR-0026 and ADR-0082). item is the name of the one that is open.
 */
export function Apps({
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
  const transport = useTransport();
  const navigate = useNavigate();
  const own = useQuery(
    ProcessService.method.listProcesses,
    { projectId },
    { refetchInterval: (query) => processRefreshInterval(query.state.data?.processes ?? []) },
  );
  // A restart shows a moment after its server took it on.
  const watchUntil = useRef(0);
  const contained = useQuery(
    ContainerAppService.method.listContainerApps,
    { projectId },
    {
      refetchInterval: (query) =>
        Date.now() < watchUntil.current
          ? 2_000
          : containerRefreshInterval(query.state.data?.apps ?? []),
    },
  );
  const sites = useQuery(SiteService.method.listSites, { projectId }).data?.sites ?? [];
  const [adding, setAdding] = useState(false);
  const [changes, setChanges] = useState<"environment" | "logins">();
  const [opened, setOpened] = useState<PartOfProcess>();
  const [busy, setBusy] = useState("");
  const [failed, setFailed] = useState<{ id: string; error: string }>();
  useAsked("app", () => setAdding(true), canManage);

  const processes = own.data?.processes ?? [];
  const apps = contained.data?.apps ?? [];
  const jobs = processes.filter((p) => p.kind === ProcessKind.SCHEDULED);
  const rows: Row[] = [
    ...processes.map((p) => ({
      id: p.id,
      name: p.name,
      what: whatItRuns(p, sites),
      how: howItRuns(p),
      order: p.kind === ProcessKind.WEB ? 0 : p.kind === ProcessKind.SCHEDULED ? 3 : 1,
      process: p,
    })),
    ...apps.map((a) => ({
      id: a.id,
      name: a.name,
      what: whatIsInContainers(a, sites),
      how: howItRuns(a),
      order: 2,
    })),
  ].sort((a, b) => rank(a) - rank(b));
  const loaded = own.data && contained.data;
  const error = own.error ?? contained.error;
  const change = async () => {
    await Promise.all([own.refetch(), contained.refetch()]);
  };
  const open = (row: Pick<Row, "name" | "process"> | undefined, at?: PartOfProcess) => {
    setOpened(at);
    void navigate({
      to: projectPath,
      params: {
        ...sectionParams(projectId, "apps"),
        item: row?.name,
        part: row && !row.process ? inContainers : undefined,
      },
      resetScroll: false,
    });
  };
  const close = () => open(undefined);
  const process = part ? undefined : processes.find((p) => p.name === item);
  const app = part === inContainers ? apps.find((a) => a.name === item) : undefined;

  /** What people do with it most, from the list. */
  async function press(row: Row, action: "start" | "restart" | "run") {
    setBusy(row.id);
    setFailed(undefined);
    try {
      if (row.process) {
        const client = createClient(ProcessService, transport);
        if (action === "run") {
          await client.runProcess({ id: row.id });
          open(row, "wrote");
        } else if (action === "start") await client.startProcess({ id: row.id });
        else await client.restartProcess({ id: row.id });
      } else {
        const client = createClient(ContainerAppService, transport);
        if (action === "start") await client.startContainerApp({ id: row.id });
        else await client.restartContainerApp({ id: row.id });
        watchUntil.current = Date.now() + watchTime;
      }
      await change();
    } catch (e) {
      setFailed({ id: row.id, error: errorMessage(e) });
    } finally {
      setBusy("");
    }
  }

  return (
    <>
      <PageHead
        title="Apps and databases"
        actions={
          canManage &&
          loaded && (
            <Button variant="primary" size="md" onClick={() => setAdding(true)}>
              <Plus aria-hidden size={16} />
              Add an app
            </Button>
          )
        }
      >
        {loaded && runsText(rows.map((r) => r.how))}
      </PageHead>
      <WhichTab projectId={projectId} current="apps" />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!loaded && !error && <p className="text-fg-muted">Loading…</p>}
      {loaded && (
        <Columns
          beside={
            <>
              <Jobs jobs={jobs} onOpen={(p) => open({ name: p.name, process: p }, "wrote")} />
              {/* Both are of use before the first app is there: it may not start without them. */}
              {(canManage || processes.length > 0 || own.data.environment.length > 0) && (
                <Known
                  variables={own.data.environment}
                  canManage={canManage}
                  onChange={() => setChanges("environment")}
                />
              )}
              {(canManage || apps.length > 0 || contained.data.registryLogins.length > 0) && (
                <Registries
                  logins={contained.data.registryLogins}
                  canManage={canManage}
                  onChange={() => setChanges("logins")}
                />
              )}
            </>
          }
        >
          {rows.length === 0 ? (
            <Card title="For more than websites">
              <p className="text-sm text-fg-muted">
                An app with Node.js or Python, a worker that goes on in the background, a job at a
                certain time, or an app from our list: all of them run here, as this project, and
                nothing else on the server can look into them.
              </p>
            </Card>
          ) : (
            <Things label="What runs">
              {rows.map((r) => (
                <Runs
                  key={r.id}
                  row={r}
                  canManage={canManage}
                  busy={busy === r.id}
                  error={failed?.id === r.id ? failed.error : undefined}
                  onOpen={(at) => open(r, at)}
                  onPress={(action) => void press(r, action)}
                />
              ))}
            </Things>
          )}
        </Columns>
      )}
      <OneProcess
        process={process}
        what={process ? whatItRuns(process, sites) : ""}
        part={opened}
        projectId={projectId}
        runtimes={own.data?.runtimes ?? []}
        canManage={canManage}
        onChange={change}
        onClose={close}
      />
      <OneContainerApp
        app={app}
        what={app ? whatIsInContainers(app, sites) : ""}
        projectId={projectId}
        canManage={canManage}
        onChange={change}
        onRestart={() => {
          watchUntil.current = Date.now() + watchTime;
        }}
        onClose={close}
      />
      {canManage && (
        <AddAnApp
          projectId={projectId}
          runtimes={own.data?.runtimes ?? []}
          open={adding}
          onClose={() => setAdding(false)}
          onDone={change}
        />
      )}
      <Aside
        open={!!changes}
        title={changes === "logins" ? "Logins for images" : "What all of them know"}
        description={
          changes === "logins"
            ? undefined
            : "Each app, worker and job here gets these variables, on top of its own."
        }
        onClose={() => setChanges(undefined)}
      >
        {changes === "environment" && (
          <Environment
            title="Environment of all processes"
            projectId={projectId}
            variables={own.data?.environment ?? []}
            canManage={canManage}
            onChange={own.refetch}
          />
        )}
        {changes === "logins" && (
          <RegistryLogins
            projectId={projectId}
            logins={contained.data?.registryLogins ?? []}
            canManage={canManage}
            onChange={contained.refetch}
          />
        )}
      </Aside>
    </>
  );
}

const rank = (r: Row) => (r.how.tone === "bad" ? -1 : r.order);

const colors: Record<HowItRuns["tone"], string> = {
  good: "text-success-fg",
  bad: "text-danger-fg",
  wait: "text-info-fg",
  quiet: "text-fg-muted",
};

function Runs({
  row: r,
  canManage,
  busy,
  error,
  onOpen,
  onPress,
}: {
  row: Row;
  canManage: boolean;
  busy: boolean;
  error?: string;
  onOpen: (at?: PartOfProcess) => void;
  onPress: (action: "start" | "restart" | "run") => void;
}) {
  const job = r.process?.kind === ProcessKind.SCHEDULED;
  const Icon = job ? Clock : !r.process ? Container : r.order === 0 ? Boxes : Cog;
  const stopped = r.how.label === "Stopped";
  const button = (text: string, press: () => void) => (
    <Button busy={busy} onClick={press} aria-label={`${text}: ${r.name}`}>
      {text}
    </Button>
  );
  return (
    <Thing
      icon={<Icon size={20} />}
      quiet
      title={
        <button type="button" className={thingLink} onClick={() => onOpen()}>
          {r.name}
        </button>
      }
      aside={
        <span className="flex flex-col">
          <span className={cx("flex items-center gap-2 font-medium", colors[r.how.tone])}>
            <span aria-hidden className="size-2 shrink-0 rounded-full bg-current" />
            {r.how.label}
          </span>
          {r.how.more && <span className="text-fg-muted">{r.how.more}</span>}
        </span>
      }
      actions={
        r.how.tone === "bad"
          ? button("Read why", () => onOpen("wrote"))
          : canManage &&
            r.how.label !== "Suspended" &&
            (stopped
              ? button("Start", () => onPress("start"))
              : job
                ? button("Run it now", () => onPress("run"))
                : button("Restart", () => onPress("restart")))
      }
    >
      {r.what}
      {error && <span className="block text-danger-fg">{error}</span>}
    </Thing>
  );
}

/** The variables that every process gets. */
function Known({
  variables,
  canManage,
  onChange,
}: {
  variables: EnvironmentVariable[];
  canManage: boolean;
  onChange: () => void;
}) {
  return (
    <Card title="What all of them know">
      <div className="flex flex-col gap-4 text-sm">
        {variables.length === 0 ? (
          <p className="text-fg-muted">
            Nothing yet: variables that each app, worker and job here gets.
          </p>
        ) : (
          <ul aria-label="Variables of all" className="divide-y divide-line border-y border-line">
            {variables.map((v) => (
              <li key={v.name} className="flex items-baseline justify-between gap-4 py-2">
                <span className="font-mono text-xs break-all">{v.name}</span>
                <span
                  className={cx(
                    "min-w-0 truncate text-end text-fg-muted",
                    !v.secret && "font-mono text-xs",
                  )}
                >
                  {v.secret ? "Hidden" : v.value}
                </span>
              </li>
            ))}
          </ul>
        )}
        {canManage && (
          <div>
            <Button onClick={onChange}>Change them</Button>
          </div>
        )}
      </div>
    </Card>
  );
}

/** With what images are fetched that not everybody may have. */
function Registries({
  logins,
  canManage,
  onChange,
}: {
  logins: RegistryLogin[];
  canManage: boolean;
  onChange: () => void;
}) {
  return (
    <Card title="Images that are not public">
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          {logins.length === 0
            ? "None yet. A login lets us fetch your private images, and more of Docker Hub."
            : `With a login at ${logins.map((l) => l.server).join(", ")}.`}
        </p>
        {canManage && (
          <div>
            <Button onClick={onChange}>Logins…</Button>
          </div>
        )}
      </div>
    </Card>
  );
}
