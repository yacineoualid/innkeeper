// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Process, ProcessKind, ProcessService, type Runtime } from "@innkeeper/api";
import { Button, Field, Notice, PrimaryButton, SegmentedControl, SelectField } from "@innkeeper/ui";
import { type FormEvent, useDeferredValue, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime } from "../../../lib/format.ts";
import {
  checkCommand,
  checkProcessName,
  memoryMiB,
  parseMemoryMiB,
  parseRuntimeKey,
  parseTimeLimitMinutes,
  runtimeKey,
  runtimeLabel,
} from "../../../lib/processes.ts";
import { TimeZones } from "../TimeZones.tsx";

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

/** Makes an app, a worker or a job, or changes one (its name and kind stay). */
export function ProcessForm({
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
  onDone: (name: string) => void;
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
      onDone(process?.name ?? name);
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={process ? `Change ${process.name}` : "Your own app"}
      onSubmit={(e) => void submit(e)}
      noValidate
      className="flex flex-col gap-4"
    >
      {!process && (
        <>
          <SegmentedControl
            legend="What it is"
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
        hint="Optional, for when you build it, such as npm ci && npm run build."
        autoComplete="off"
        spellCheck={false}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <PrimaryButton busy={busy}>{process ? "Save" : "Add it"}</PrimaryButton>
        <Button size="md" disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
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
