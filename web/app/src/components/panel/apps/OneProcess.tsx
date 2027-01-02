// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Process, ProcessKind, ProcessService, type Runtime } from "@innkeeper/api";
import { Aside, Badge, Button, Notice } from "@innkeeper/ui";
import { Hammer, Pencil, ScrollText, Trash2, Variable } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { inWords } from "../../../lib/format.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { describeProcessState, runtimeLabel } from "../../../lib/processes.ts";
import { howItRuns, nextWhen } from "../../../lib/runs.ts";
import { Opens } from "../../Opens.tsx";
import { LastOutput } from "../LastOutput.tsx";
import { ProcessBuild } from "../ProcessBuild.tsx";
import { ProcessLogs } from "../ProcessLogs.tsx";
import { ProcessRuns } from "../ProcessRuns.tsx";
import { Environment } from "./Environment.tsx";
import { ProcessForm } from "./ProcessForm.tsx";

/** What of it is open: what it wrote, how it is built, what it knows, its settings, and its end. */
export type PartOfProcess = "wrote" | "build" | "knows" | "change" | "remove";

/** An app, a worker or a job of a project's own, at the side of the list (ADR-0025 and ADR-0082). */
export function OneProcess({
  process: p,
  what,
  part,
  ...rest
}: {
  process: Process | undefined;
  /** What it is, in a line. */
  what: string;
  part?: PartOfProcess;
  projectId: string;
  runtimes: Runtime[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  if (!p) return null;
  return (
    <Aside open title={p.name} description={what} onClose={rest.onClose}>
      <Parts key={p.id} process={p} part={part} {...rest} />
    </Aside>
  );
}

function Parts({
  process: p,
  part,
  projectId,
  runtimes,
  canManage,
  onChange,
  onClose,
}: {
  process: Process;
  part?: PartOfProcess;
  projectId: string;
  runtimes: Runtime[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const [open, setOpen] = useState(part);
  // Counts the runs and builds asked for, each of which reads them again.
  const [asked, setAsked] = useState(0);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  const { tone, detail, output } = describeProcessState(p);
  const s = p.settings;
  const job = p.kind === ProcessKind.SCHEDULED;
  // Whether a build that succeeds restarts it.
  const restarts = !job && !p.stopped;
  const toggle = (what: PartOfProcess) => () => setOpen(open === what ? undefined : what);

  /**
   * Starts, stops or restarts it, runs a job once, or builds it, and shows the run or the build. Then the
   * list is read again.
   */
  async function control(action: "start" | "stop" | "restart" | "run" | "build" | "remove") {
    setBusy(action);
    setError(undefined);
    const client = createClient(ProcessService, transport);
    try {
      if (action === "start") await client.startProcess({ id: p.id });
      else if (action === "stop") await client.stopProcess({ id: p.id });
      else if (action === "restart") await client.restartProcess({ id: p.id });
      else if (action === "remove") await client.removeProcess({ id: p.id });
      else if (action === "build") {
        await client.buildProcess({ id: p.id });
        setAsked((n) => n + 1);
        setOpen("build");
      } else {
        await client.runProcess({ id: p.id });
        setAsked((n) => n + 1);
        setOpen("wrote");
      }
      await onChange();
      if (action === "remove") onClose();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  const press = (action: "start" | "stop" | "restart" | "run", text: string) => (
    <Button
      size="md"
      busy={busy === action}
      disabled={busy !== ""}
      onClick={() => void control(action)}
      aria-label={`${text}: ${p.name}`}
    >
      {text}
    </Button>
  );
  const knows = p.environment.length;
  return (
    <>
      <div className="flex flex-col gap-3">
        <div>
          <Badge tone={tone}>{howItRuns(p).label}</Badge>
        </div>
        {detail && <p className="text-fg-muted">{detail}</p>}
        <LastOutput lines={output} />
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div className="flex flex-wrap gap-2.5">
            {p.stopped ? (
              press("start", "Start")
            ) : (
              <>
                {job ? press("run", "Run it now") : press("restart", "Restart")}
                {press("stop", "Stop")}
              </>
            )}
          </div>
        )}
      </div>
      <Facts>
        <Fact name="Command" mono>
          {s?.command}
        </Fact>
        <Fact name="Runs with">{runtimeLabel(s?.runtime)}</Fact>
        <Fact name="Folder" mono>
          ~/{s?.folder ?? ""}
        </Fact>
        {p.kind === ProcessKind.WEB && (
          <Fact name="Port">
            {p.port}
            {s?.healthPath ? (
              <>
                , asked at <span className="font-mono text-xs">{s.healthPath}</span>
              </>
            ) : (
              ""
            )}
          </Fact>
        )}
        {job && (
          <>
            <Fact name="Schedule">
              <span className="font-mono text-xs">{s?.schedule}</span> ({s?.timeZone || "UTC"}),
              within {Math.round((s?.timeLimitSeconds ?? 0) / 60)} minutes
            </Fact>
            {p.nextRuns[0] && <Fact name="Next run">{nextWhen(p.nextRuns[0])}</Fact>}
          </>
        )}
        {s && s.memoryMaxBytes > 0n && (
          <Fact name="Memory">at most {formatBytes(s.memoryMaxBytes)}</Fact>
        )}
      </Facts>
      <div className="divide-y divide-line border-y border-line">
        <Opens
          icon={<ScrollText size={20} />}
          title={job ? "Its last runs" : "What it wrote"}
          says={job ? "How each went, and what it said" : "The last 200 lines"}
          open={open === "wrote"}
          onToggle={toggle("wrote")}
        >
          {job ? <ProcessRuns key={asked} process={p} /> : <ProcessLogs process={p} />}
        </Opens>
        {s?.buildCommand && (
          <Opens
            icon={<Hammer size={20} />}
            title="How it is built"
            says={<span className="font-mono text-xs break-all">{s.buildCommand}</span>}
            open={open === "build"}
            onToggle={toggle("build")}
          >
            <div className="flex flex-col gap-3">
              {canManage && (
                <div>
                  <Button
                    busy={busy === "build"}
                    disabled={busy !== ""}
                    onClick={() => void control("build")}
                    aria-label={restarts ? `Build and restart ${p.name}` : `Build ${p.name}`}
                  >
                    {restarts ? "Build and restart" : "Build"}
                  </Button>
                </div>
              )}
              <ProcessBuild
                key={asked}
                process={p}
                canManage={canManage}
                onEnd={() => void onChange()}
              />
            </div>
          </Opens>
        )}
        <Opens
          icon={<Variable size={20} />}
          title="What it alone knows"
          says={
            knows === 0
              ? "No variables of its own"
              : `${inWords(knows)} ${knows === 1 ? "variable" : "variables"}`
          }
          open={open === "knows"}
          onToggle={toggle("knows")}
        >
          <Environment
            title={`Environment of ${p.name}`}
            projectId={projectId}
            processId={p.id}
            variables={p.environment}
            canManage={canManage}
            onChange={onChange}
          />
        </Opens>
        {canManage && (
          <>
            <Opens
              icon={<Pencil size={20} />}
              title="Change it"
              says="Its command, its folder, and what it may use"
              open={open === "change"}
              onToggle={toggle("change")}
            >
              <ProcessForm
                projectId={projectId}
                runtimes={runtimes}
                process={p}
                onClose={() => setOpen(undefined)}
                onDone={() => {
                  setOpen(undefined);
                  void onChange();
                }}
              />
            </Opens>
            <Opens
              icon={<Trash2 size={20} />}
              title="Remove it"
              says="It stops. Its files stay"
              danger
              open={open === "remove"}
              onToggle={toggle("remove")}
            >
              <div className="flex flex-col gap-3">
                <p>
                  It stops, and its server removes it.
                  {p.kind === ProcessKind.WEB && " Sites that lead to it answer with an error."}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="danger"
                    busy={busy === "remove"}
                    onClick={() => void control("remove")}
                  >
                    Remove {p.name}
                  </Button>
                  <Button disabled={busy !== ""} onClick={() => setOpen(undefined)}>
                    Keep it
                  </Button>
                </div>
              </div>
            </Opens>
          </>
        )}
      </div>
    </>
  );
}

/** Facts about one thing, one below the other. */
export function Facts({ children }: { children: ReactNode }) {
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-2 [&_dt]:text-fg-muted">
      {children}
    </dl>
  );
}

export function Fact({
  name,
  mono = false,
  children,
}: {
  name: string;
  /** It is to be read letter by letter, such as a command. */
  mono?: boolean;
  children: ReactNode;
}) {
  return (
    <>
      <dt>{name}</dt>
      <dd className={mono ? "font-mono text-xs leading-5 break-all" : "[overflow-wrap:anywhere]"}>
        {children}
      </dd>
    </>
  );
}
