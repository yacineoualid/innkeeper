// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Updates as State,
  UpdateResult,
  type UpdateRun,
  type UpdateRunServer,
  UpdateService,
  UpdateStep,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  Card,
  Checkbox,
  Dialog,
  Notice,
  needButton,
  Spinner,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Check, Circle, X } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { behind, goesOn, type Line, linesOf, names, standing } from "../../lib/updates.ts";
import { useStepUp } from "../StepUp.tsx";

/** Starts updates, and tells what is wrong with that. */
function useInstall(onStarted: () => void) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  async function install(version: string, withoutBackup: boolean) {
    setBusy(true);
    setProblem(undefined);
    try {
      await stepUp(() =>
        createClient(UpdateService, transport).installUpdate({ version, withoutBackup }),
      );
      await queryClient.invalidateQueries();
      onStarted();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return { busy, problem, install, forget: () => setProblem(undefined) };
}

/** The button that installs a version, and the dialog that says what happens. */
export function InstallButton({
  version,
  state,
  lit = false,
}: {
  version: string;
  state: State;
  /** It stands on the lamp. */
  lit?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [without, setWithout] = useState(false);
  const { busy, problem, install, forget } = useInstall(() => setOpen(false));
  const others = state.servers.length > 1;
  return (
    <>
      <button
        type="button"
        className={lit ? needButton : buttonClasses({ variant: "primary" })}
        disabled={goesOn(state.run)}
        onClick={() => {
          setWithout(false);
          forget();
          setOpen(true);
        }}
      >
        Install {version}…
      </button>
      <Dialog
        open={open}
        onOpenChange={(o) => !o && !busy && setOpen(false)}
        title={`Install Innkeeper ${version}`}
        description="It takes about a minute. Your sites run on. The panel is away for some seconds, and this page waits for it."
        footer={
          <>
            <Button onClick={() => setOpen(false)} disabled={busy}>
              Cancel
            </Button>
            <Button variant="primary" busy={busy} onClick={() => void install(version, without)}>
              Install it now
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-4 text-sm">
          <ul className="flex list-disc flex-col gap-1 pl-5">
            <li>If something does not work afterwards, {state.version} comes back by itself.</li>
            <li>Nobody can change anything in Innkeeper meanwhile.</li>
            {others && <li>The server of the panel comes first, then the others one by one.</li>}
          </ul>
          {state.backsUp && (
            <Checkbox
              label="Do not back up Innkeeper itself first"
              hint="The backup takes a moment longer, and is what you need if the server is lost on the way."
              checked={without}
              disabled={busy}
              onChange={(e) => setWithout(e.target.checked)}
            />
          )}
          {problem && <Notice tone="danger">{problem}</Notice>}
        </div>
      </Dialog>
    </>
  );
}

/** Offers to bring the servers that are behind to the version that runs. */
export function Behind({ state, canManage }: { state: State; canManage: boolean }) {
  const { busy, problem, install } = useInstall(() => undefined);
  const list = behind(state);
  if (list.length === 0 || goesOn(state.run)) return null;
  return (
    <Notice
      tone="warning"
      title={`${names(list)} ${list.length === 1 ? "runs" : "run"} an older version`}
      action={
        canManage &&
        !state.impossible && (
          <Button size="sm" busy={busy} onClick={() => void install(state.version, true)}>
            Bring to {state.version}
          </Button>
        )
      }
    >
      Innkeeper works with the version before, but new things may be missing there.
      {problem && <p className="mt-1 font-medium">{problem}</p>}
    </Notice>
  );
}

/** How far an update is, or how the last one ended. */
export function RunCard({ run, state, away }: { run: UpdateRun; state: State; away: boolean }) {
  const under = goesOn(run);
  const { label, tone } = standing(run.result);
  const main = state.servers.find((s) => s.main);
  const first = run.servers.find((s) => s.nodeId === main?.nodeId);
  const others = run.servers.filter((s) => s !== first);
  const installed = run.result === UpdateResult.INSTALLED;
  return (
    <Card
      title={under ? `Innkeeper ${run.version} is being installed` : `Update to ${run.version}`}
      description={runText(run)}
      actions={<Badge tone={tone}>{label}</Badge>}
    >
      <div className="flex flex-col gap-4 text-sm">
        {run.problem && (
          <Notice
            tone={run.result === UpdateResult.BROKEN ? "danger" : "warning"}
            title={installed ? undefined : problemTitle(run)}
          >
            <span className="break-words">{run.problem}</span>
          </Notice>
        )}
        {run.result === UpdateResult.BROKEN && <LookHere />}
        {under && away && (
          <Notice tone="info">The panel starts again. This page waits for it.</Notice>
        )}
        {first && !installed && (
          <ol className="flex flex-col gap-2" aria-label="Steps">
            {linesOf(run, first, beforeOf(state, run)).map((line) => (
              <StepLine key={line.text} line={line} />
            ))}
          </ol>
        )}
        {others.length > 0 && (
          <ul className="flex flex-col gap-2" aria-label="Other servers">
            {others.map((s) => (
              <Other key={s.nodeId} server={s} under={under} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

/** The version from which an update that has not ended well started. */
function beforeOf(state: State, run: UpdateRun): string {
  return state.version === run.version ? "the version before" : state.version;
}

function runText(run: UpdateRun): string {
  const by = run.startedBy ? ` by ${run.startedBy}` : "";
  if (run.endedAt) return `Ended on ${formatTime(run.endedAt)}. Started${by}.`;
  return `Started on ${formatTime(run.startedAt)}${by}.`;
}

function problemTitle(run: UpdateRun): string {
  switch (run.result) {
    case UpdateResult.WENT_BACK:
      return "It did not work, and the version before runs again";
    case UpdateResult.BROKEN:
      return "It did not work, and somebody has to look";
    default:
      return "Nothing was changed";
  }
}

function LookHere() {
  return (
    <p>
      Your sites may run on all the same. What to do is{" "}
      <a
        href="https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/updates.md#when-an-update-fails"
        target="_blank"
        rel="noreferrer"
        className="font-medium underline underline-offset-4"
      >
        in the guide
      </a>
      .
    </p>
  );
}

const progressWords = { done: "Done", now: "Under way", next: "Not yet", failed: "Failed" };

function StepLine({ line }: { line: Line }) {
  return (
    <li className="flex items-center gap-2" aria-current={line.progress === "now" || undefined}>
      <ProgressMark progress={line.progress} />
      <span className={line.progress === "next" ? "text-fg-muted" : undefined}>{line.text}</span>
      <span className="sr-only">: {progressWords[line.progress]}</span>
    </li>
  );
}

function ProgressMark({ progress }: { progress: Line["progress"] }) {
  switch (progress) {
    case "done":
      return <Check aria-hidden size={16} className="shrink-0 text-success-fg" />;
    case "failed":
      return <X aria-hidden size={16} className="shrink-0 text-danger-fg" />;
    case "now":
      return <Spinner size={16} />;
    default:
      return <Circle aria-hidden size={16} className="shrink-0 text-fg-muted" />;
  }
}

function Other({ server: s, under }: { server: UpdateRunServer; under: boolean }) {
  const waiting = s.result === UpdateResult.UNSPECIFIED && s.step === UpdateStep.UNSPECIFIED;
  const { label, tone } = waiting
    ? { label: under ? "Waits" : "Not updated", tone: "neutral" as const }
    : standing(s.result);
  return (
    <li className="flex flex-col gap-1 border-t border-line pt-2">
      <span className="flex items-center justify-between gap-3">
        <span className="min-w-0 break-words font-medium">{s.name}</span>
        <Badge tone={tone}>{label}</Badge>
      </span>
      {s.problem && <span className="break-words text-fg-muted">{s.problem}</span>}
    </li>
  );
}
