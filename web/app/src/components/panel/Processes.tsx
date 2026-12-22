// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type EnvironmentVariable,
  type Process,
  ProcessKind,
  ProcessService,
  type Runtime,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  Dialog,
  DialogClose,
  EmptyState,
  Field,
  Notice,
  PrimaryButton,
  SegmentedControl,
  SelectField,
} from "@innkeeper/ui";
import { Cog, Plus } from "lucide-react";
import { type FormEvent, useDeferredValue, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import {
  checkCommand,
  checkProcessName,
  checkVariableName,
  describeProcessState,
  kindLabels,
  memoryMiB,
  parseMemoryMiB,
  parseRuntimeKey,
  parseTimeLimitMinutes,
  processRefreshInterval,
  runtimeKey,
  runtimeLabel,
} from "../../lib/processes.ts";
import { ProcessBuild } from "./ProcessBuild.tsx";
import { ProcessLogs } from "./ProcessLogs.tsx";
import { ProcessRuns } from "./ProcessRuns.tsx";

/**
 * A project's web apps, workers and scheduled jobs, and the environment
 * they get (ADR-0025). Its server runs them as the project's user, in its
 * sandbox.
 */
export function ProcessesCard({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(
    ProcessService.method.listProcesses,
    { projectId },
    { refetchInterval: (query) => processRefreshInterval(query.state.data?.processes ?? []) },
  );
  const [creating, setCreating] = useState(false);
  const processes = data?.processes ?? [];
  const runtimes = data?.runtimes ?? [];
  return (
    <Card
      title="Apps, workers and scheduled jobs"
      actions={
        canManage &&
        data && (
          <Button onClick={() => setCreating(true)}>
            <Plus aria-hidden size={14} />
            New process
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && processes.length === 0 && (
          <EmptyState icon={<Cog size={28} />} title="No processes yet">
            A Node.js or Python app, a queue worker, or a job on a schedule: each runs as the
            project's user, in its sandbox.
          </EmptyState>
        )}
        {processes.length > 0 && (
          <ul aria-label="Processes" className="divide-y divide-line">
            {processes.map((p) => (
              <ProcessItem
                key={p.id}
                process={p}
                projectId={projectId}
                runtimes={runtimes}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
        {data && (
          <Environment
            title="Environment of all processes"
            projectId={projectId}
            variables={data.environment}
            canManage={canManage}
            onChange={refetch}
          />
        )}
      </div>
      {creating && (
        <ProcessDialog
          projectId={projectId}
          runtimes={runtimes}
          onClose={() => setCreating(false)}
          onDone={() => {
            setCreating(false);
            void refetch();
          }}
        />
      )}
    </Card>
  );
}

function ProcessItem({
  process: p,
  projectId,
  runtimes,
  canManage,
  onChange,
}: {
  process: Process;
  projectId: string;
  runtimes: Runtime[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [editing, setEditing] = useState(false);
  const [showEnv, setShowEnv] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [showLogs, setShowLogs] = useState(false);
  const [showBuild, setShowBuild] = useState(false);
  // Counts the runs and builds asked for, each of which reads them again.
  const [asked, setAsked] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail, output } = describeProcessState(p);
  const outputId = useId();
  const s = p.settings;
  const job = p.kind === ProcessKind.SCHEDULED;
  // Whether a build that succeeds restarts it.
  const restarts = !job && !p.stopped;

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ProcessService, transport).removeProcess({ id: p.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  /**
   * Starts, stops or restarts the process, or runs a scheduled job once, or
   * builds the process, and shows the runs or the build, then refreshes the
   * list.
   */
  async function control(action: "start" | "stop" | "restart" | "run" | "build") {
    setBusy(true);
    setError(undefined);
    const client = createClient(ProcessService, transport);
    try {
      if (action === "start") await client.startProcess({ id: p.id });
      else if (action === "stop") await client.stopProcess({ id: p.id });
      else if (action === "restart") await client.restartProcess({ id: p.id });
      else if (action === "build") {
        await client.buildProcess({ id: p.id });
        setAsked((n) => n + 1);
        setShowBuild(true);
      } else {
        await client.runProcess({ id: p.id });
        setAsked((n) => n + 1);
        setShowLogs(true);
      }
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{p.name}</h3>
          <Badge tone="neutral">{kindLabels[p.kind]}</Badge>
          <Badge tone={tone}>{label}</Badge>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={() => setShowLogs((v) => !v)}
            aria-expanded={showLogs}
            aria-label={`${job ? "Runs" : "Logs"} of ${p.name}`}
          >
            {job ? "Runs" : "Logs"}
          </Button>
          {canManage && !p.stopped && job && (
            <Button
              busy={busy}
              onClick={() => void control("run")}
              aria-label={`Run ${p.name} now`}
            >
              Run now
            </Button>
          )}
          {canManage && p.stopped && (
            <Button
              busy={busy}
              onClick={() => void control("start")}
              aria-label={`Start ${p.name}`}
            >
              Start
            </Button>
          )}
          {canManage && !p.stopped && (
            <Button busy={busy} onClick={() => void control("stop")} aria-label={`Stop ${p.name}`}>
              Stop
            </Button>
          )}
          {canManage && !p.stopped && !job && (
            <Button
              busy={busy}
              onClick={() => void control("restart")}
              aria-label={`Restart ${p.name}`}
            >
              Restart
            </Button>
          )}
        </div>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setShowEnv((v) => !v)} aria-expanded={showEnv}>
              Environment
            </Button>
            <Button onClick={() => setEditing(true)} aria-label={`Change ${p.name}`}>
              Change
            </Button>
            {removing ? (
              <>
                <Button variant="danger" busy={busy} onClick={() => void remove()}>
                  Remove {p.name}
                </Button>
                <Button onClick={() => setRemoving(false)} disabled={busy}>
                  Keep
                </Button>
              </>
            ) : (
              <Button onClick={() => setRemoving(true)} aria-label={`Remove ${p.name}`}>
                Remove
              </Button>
            )}
          </div>
        )}
      </div>
      {detail && <p className="text-sm text-fg-muted">{detail}</p>}
      {showLogs && (job ? <ProcessRuns key={asked} process={p} /> : <ProcessLogs process={p} />)}
      {output.length > 0 && (
        <figure className="flex flex-col gap-1" aria-labelledby={outputId}>
          <figcaption id={outputId} className="text-xs text-fg-muted">
            Its last output
          </figcaption>
          <pre className="max-h-48 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs whitespace-pre-wrap break-all">
            {output.join("\n")}
          </pre>
        </figure>
      )}
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        <dt className="text-fg-muted">Command</dt>
        <dd className="font-mono text-xs leading-5 break-all">{s?.command}</dd>
        <dt className="text-fg-muted">Runs</dt>
        <dd>
          {runtimeLabel(s?.runtime)}, in{" "}
          <span className="font-mono text-xs break-all">~/{s?.folder ?? ""}</span>
        </dd>
        {p.kind === ProcessKind.WEB && (
          <>
            <dt className="text-fg-muted">Port</dt>
            <dd>
              {p.port}
              {s?.healthPath ? (
                <>
                  , health check <span className="font-mono text-xs">{s.healthPath}</span>
                </>
              ) : (
                ", the port's connections checked"
              )}
            </dd>
          </>
        )}
        {job && (
          <>
            <dt className="text-fg-muted">Schedule</dt>
            <dd>
              <span className="font-mono text-xs">{s?.schedule}</span> ({s?.timeZone || "UTC"}),
              within {Math.round((s?.timeLimitSeconds ?? 0) / 60)} minutes
            </dd>
            {p.nextRuns[0] && (
              <>
                <dt className="text-fg-muted">Next run</dt>
                <dd>{formatTime(p.nextRuns[0])}</dd>
              </>
            )}
          </>
        )}
        {s && s.memoryMaxBytes > 0n && (
          <>
            <dt className="text-fg-muted">Memory</dt>
            <dd>at most {formatBytes(s.memoryMaxBytes)}</dd>
          </>
        )}
        {s?.buildCommand && (
          <>
            <dt className="text-fg-muted sm:self-center">Build</dt>
            <dd className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-xs leading-5 break-all">{s.buildCommand}</span>
              {canManage && (
                <Button
                  busy={busy}
                  onClick={() => void control("build")}
                  aria-label={restarts ? `Build and restart ${p.name}` : `Build ${p.name}`}
                >
                  {restarts ? "Build and restart" : "Build"}
                </Button>
              )}
              <Button
                onClick={() => setShowBuild((v) => !v)}
                aria-expanded={showBuild}
                aria-label={`Last build of ${p.name}`}
              >
                Last build
              </Button>
            </dd>
          </>
        )}
      </dl>
      {showBuild && s?.buildCommand && (
        <ProcessBuild key={asked} process={p} canManage={canManage} onEnd={() => void onChange()} />
      )}
      {removing && (
        <p className="text-sm">
          The process stops, and its server removes it.
          {p.kind === ProcessKind.WEB && " Sites routed to it answer with an error."}
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {showEnv && (
        <Environment
          title={`Environment of ${p.name}`}
          projectId={projectId}
          processId={p.id}
          variables={p.environment}
          canManage={canManage}
          onChange={onChange}
        />
      )}
      {editing && (
        <ProcessDialog
          projectId={projectId}
          runtimes={runtimes}
          process={p}
          onClose={() => setEditing(false)}
          onDone={() => {
            setEditing(false);
            void onChange();
          }}
        />
      )}
    </li>
  );
}

const kindOptions = [
  { value: String(ProcessKind.WEB), label: "Web app" },
  { value: String(ProcessKind.WORKER), label: "Worker" },
  { value: String(ProcessKind.SCHEDULED), label: "Scheduled job" },
];

const kindHints: Record<ProcessKind, string> = {
  [ProcessKind.UNSPECIFIED]: "",
  [ProcessKind.WEB]:
    "It listens on the port in $PORT, on 127.0.0.1; sites route their visitors to it.",
  [ProcessKind.WORKER]:
    "It runs in the background, such as a queue worker, and restarts if it stops.",
  [ProcessKind.SCHEDULED]: "It runs on a schedule, such as Laravel's schedule:run every minute.",
};

/** Creates a process, or changes one (its name and kind stay). */
function ProcessDialog({
  projectId,
  runtimes,
  process,
  onClose,
  onDone,
}: {
  projectId: string;
  runtimes: Runtime[];
  process?: Process;
  onClose: () => void;
  onDone: () => void;
}) {
  const transport = useTransport();
  const s = process?.settings;
  const [kind, setKind] = useState<ProcessKind>(process?.kind ?? ProcessKind.WEB);
  const [name, setName] = useState(process?.name ?? "");
  const [runtime, setRuntime] = useState(runtimeKey(s?.runtime ?? runtimes[1]));
  const [folder, setFolder] = useState(s?.folder ?? "");
  const [command, setCommand] = useState(s?.command ?? "");
  const [healthPath, setHealthPath] = useState(s?.healthPath ?? "");
  const [schedule, setSchedule] = useState(s?.schedule ?? "* * * * *");
  const [timeZone, setTimeZone] = useState(s?.timeZone ?? "");
  const [timeLimit, setTimeLimit] = useState(
    s?.timeLimitSeconds ? String(Math.round(s.timeLimitSeconds / 60)) : "",
  );
  const [memory, setMemory] = useState(memoryMiB(s?.memoryMaxBytes ?? 0n));
  const [build, setBuild] = useState(s?.buildCommand ?? "");
  const [errors, setErrors] = useState<Record<string, string | undefined>>({});
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const mem = parseMemoryMiB(memory);
    const limit = kind === ProcessKind.SCHEDULED ? parseTimeLimitMinutes(timeLimit) : 0;
    const found = {
      name: process ? undefined : checkProcessName(name),
      command: checkCommand(command),
      build: build.trim() ? checkCommand(build, "the build command") : undefined,
      memory: typeof mem === "string" ? mem : undefined,
      timeLimit: typeof limit === "string" ? limit : undefined,
    };
    setErrors(found);
    setError(undefined);
    if (
      Object.values(found).some(Boolean) ||
      typeof mem === "string" ||
      typeof limit === "string"
    ) {
      return;
    }
    const settings = {
      command,
      folder,
      runtime: parseRuntimeKey(runtime),
      memoryMaxBytes: mem,
      healthPath: kind === ProcessKind.WEB ? healthPath : "",
      schedule: kind === ProcessKind.SCHEDULED ? schedule : "",
      timeZone: kind === ProcessKind.SCHEDULED ? timeZone : "",
      timeLimitSeconds: limit,
      buildCommand: build.trim(),
    };
    setBusy(true);
    try {
      const client = createClient(ProcessService, transport);
      if (process) await client.updateProcess({ id: process.id, settings });
      else await client.createProcess({ projectId, name, kind, settings });
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Dialog
      title={process ? `Change ${process.name}` : "New process"}
      open
      onOpenChange={(o) => {
        if (!o && !busy) onClose();
      }}
    >
      <form onSubmit={(e) => void submit(e)} noValidate className="flex flex-col gap-4">
        {!process && (
          <>
            <SegmentedControl
              legend="Kind"
              name="kind"
              options={kindOptions}
              value={String(kind)}
              onChange={(v) => setKind(Number(v) as ProcessKind)}
            />
            <p className="-mt-2 text-xs text-fg-muted">{kindHints[kind]}</p>
            <Field
              label="Name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              error={errors.name}
              hint="Such as api or queue: 2 to 32 lowercase letters, digits and hyphens."
              autoComplete="off"
              spellCheck={false}
            />
          </>
        )}
        <SelectField label="Runtime" value={runtime} onChange={(e) => setRuntime(e.target.value)}>
          {runtimes.map((r) => (
            <option key={runtimeKey(r)} value={runtimeKey(r)}>
              {runtimeLabel(r)}
            </option>
          ))}
        </SelectField>
        <Field
          label="Folder"
          value={folder}
          onChange={(e) => setFolder(e.target.value)}
          hint="Where it runs, from the project's home, such as apps/api; empty for the home."
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Command"
          value={command}
          onChange={(e) => setCommand(e.target.value)}
          error={errors.command}
          hint="One line, run by bash, such as node server.js or php artisan queue:work."
          autoComplete="off"
          spellCheck={false}
        />
        {kind === ProcessKind.WEB && (
          <Field
            label="Health-check path"
            value={healthPath}
            onChange={(e) => setHealthPath(e.target.value)}
            hint="Such as /healthz, asked every 30 seconds; empty to check the port only."
            autoComplete="off"
            spellCheck={false}
          />
        )}
        {kind === ProcessKind.SCHEDULED && (
          <>
            <Field
              label="Schedule"
              value={schedule}
              onChange={(e) => setSchedule(e.target.value)}
              hint="cron's five fields: minute, hour, day of the month, month, day of the week; or @hourly, @daily, @weekly."
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Time zone"
              value={timeZone}
              onChange={(e) => setTimeZone(e.target.value)}
              placeholder="UTC"
              hint="Such as Europe/Paris; empty for UTC."
              list="ik-time-zones"
              autoComplete="off"
              spellCheck={false}
            />
            <TimeZones />
            <SchedulePreview schedule={schedule} timeZone={timeZone} />
            <Field
              label="Time limit, in minutes"
              value={timeLimit}
              onChange={(e) => setTimeLimit(e.target.value)}
              error={errors.timeLimit}
              placeholder="60"
              inputMode="numeric"
              hint="A run still going after it is ended. A run due while the last one still runs is skipped."
            />
          </>
        )}
        <Field
          label="Memory cap, in MiB"
          value={memory}
          onChange={(e) => setMemory(e.target.value)}
          error={errors.memory}
          inputMode="numeric"
          hint="Optional, at least 64; the project's own limit applies anyway."
        />
        <Field
          label="Build command"
          value={build}
          onChange={(e) => setBuild(e.target.value)}
          error={errors.build}
          hint="Optional, run when you build, such as npm ci && npm run build."
          autoComplete="off"
          spellCheck={false}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-2">
          <DialogClose asChild>
            <Button disabled={busy}>Cancel</Button>
          </DialogClose>
          <PrimaryButton busy={busy}>{process ? "Save" : "Create process"}</PrimaryButton>
        </div>
      </form>
    </Dialog>
  );
}

/** The time zones the browser knows, for the time zone field. */
function TimeZones() {
  const zones =
    typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  return (
    <datalist id="ik-time-zones">
      {zones.map((z) => (
        <option key={z} value={z} />
      ))}
    </datalist>
  );
}

/** A schedule's next runs, as the control plane reads it. */
function SchedulePreview({ schedule, timeZone }: { schedule: string; timeZone: string }) {
  const s = useDeferredValue(schedule);
  const z = useDeferredValue(timeZone);
  const preview = useQuery(
    ProcessService.method.previewSchedule,
    { schedule: s, timeZone: z },
    { enabled: s.trim() !== "", retry: false },
  );
  return (
    <div aria-live="polite" className="text-sm">
      {preview.error ? (
        <p className="text-danger-fg">{errorMessage(preview.error)}</p>
      ) : preview.data ? (
        <div>
          <p className="text-fg-muted">Next runs, in your time:</p>
          <ul aria-label="Next runs" className="mt-1 list-disc pl-5">
            {preview.data.nextRuns.map((t) => (
              <li key={timestampDate(t).toISOString()}>{formatTime(t)}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  );
}

/** The variables of the project's environment or of one process's own. */
function Environment({
  title,
  projectId,
  processId,
  variables,
  canManage,
  onChange,
}: {
  title: string;
  projectId: string;
  processId?: string;
  variables: EnvironmentVariable[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [secret, setSecret] = useState(false);
  const [nameError, setNameError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const client = createClient(ProcessService, transport);

  async function set(event: FormEvent) {
    event.preventDefault();
    const n = checkVariableName(name);
    setNameError(n);
    setError(undefined);
    if (n) return;
    setBusy(true);
    try {
      await client.setEnvironmentVariable({
        projectId,
        processId: processId ?? "",
        name,
        value,
        secret,
      });
      setName("");
      setValue("");
      setSecret(false);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function remove(variable: string) {
    setError(undefined);
    try {
      await client.removeEnvironmentVariable({
        projectId,
        processId: processId ?? "",
        name: variable,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
  }

  return (
    <section aria-label={title} className="flex flex-col gap-3 rounded-lg border border-line p-3">
      <h4 className="text-sm font-medium">{title}</h4>
      {variables.length === 0 ? (
        <p className="text-sm text-fg-muted">No variables yet.</p>
      ) : (
        <ul
          aria-label={`Variables: ${title}`}
          className="flex flex-col divide-y divide-line text-sm"
        >
          {variables.map((v) => (
            <li key={v.name} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
              <div className="min-w-0">
                <span className="font-mono text-xs font-medium">{v.name}</span>{" "}
                {v.secret ? (
                  <span className="text-xs text-fg-muted">
                    secret, set {formatTime(v.updatedAt)}
                  </span>
                ) : (
                  <span className="font-mono text-xs break-all text-fg-muted">= {v.value}</span>
                )}
              </div>
              {canManage && (
                <Button
                  variant="ghost"
                  onClick={() => void remove(v.name)}
                  aria-label={`Remove ${v.name}`}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {canManage && (
        <form
          aria-label={`New variable: ${title}`}
          onSubmit={(e) => void set(e)}
          noValidate
          className="flex flex-col gap-3"
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <Field
              label="Name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              error={nameError}
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Value"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              type={secret ? "password" : "text"}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          <Checkbox
            label="Secret"
            hint="Sealed, and never shown again. Setting a name that is there replaces its value."
            checked={secret}
            onChange={(e) => setSecret(e.target.checked)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <div>
            <Button type="submit" busy={busy}>
              Set variable
            </Button>
          </div>
        </form>
      )}
    </section>
  );
}
