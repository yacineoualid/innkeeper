// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Process, ProcessKind, ProcessRunState, ProcessService } from "@innkeeper/api";
import { Badge, Button, Notice } from "@innkeeper/ui";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeRun, logTime } from "../../lib/processes.ts";
import { LogOutput } from "./LogOutput.tsx";

/**
 * A process's last build and its output (ADR-0025, decision 9), read from
 * its server when it opens, and again every other second while the build goes
 * on. onEnd is called when a build shown as going on has ended.
 */
export function ProcessBuild({
  process,
  canManage,
  onEnd,
}: {
  process: Process;
  canManage: boolean;
  onEnd: () => void;
}) {
  const transport = useTransport();
  const { data, error, isFetching, isPending, refetch } = useQuery(
    ProcessService.method.readProcessBuild,
    { id: process.id, lines: 500 },
    {
      staleTime: 0,
      refetchOnWindowFocus: false,
      retry: false,
      refetchInterval: (query) =>
        query.state.data?.build?.state === ProcessRunState.RUNNING ? 2_000 : false,
    },
  );
  const [stopping, setStopping] = useState(false);
  const [stopError, setStopError] = useState<string>();
  const build = data?.build;
  const running = build?.state === ProcessRunState.RUNNING;

  const was = useRef(running);
  useEffect(() => {
    if (was.current && !running) onEnd();
    was.current = running;
  }, [running, onEnd]);

  async function stop() {
    setStopping(true);
    setStopError(undefined);
    try {
      await createClient(ProcessService, transport).stopProcessBuild({ id: process.id });
    } catch (e) {
      setStopError(errorMessage(e));
    }
    await refetch();
    setStopping(false);
  }

  const { label, tone, detail } = build
    ? describeRun(build)
    : { label: "", tone: "neutral" as const, detail: "" };
  return (
    <section
      aria-label={`Last build of ${process.name}`}
      className="flex flex-col gap-3 rounded-lg border border-line p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div role="status" className="flex flex-wrap items-center gap-2 text-sm">
          {build && (
            <>
              <span className="tabular-nums">{logTime(build.startedAt)}</span>
              <Badge tone={tone}>{running ? "Building" : label}</Badge>
              {detail && <span className="text-fg-muted">{detail}</span>}
            </>
          )}
          {data && !build && <span className="text-fg-muted">No build yet.</span>}
          {isPending && <span className="text-fg-muted">Loading…</span>}
        </div>
        {running && canManage ? (
          <Button busy={stopping} onClick={() => void stop()}>
            Stop build
          </Button>
        ) : (
          <Button busy={isFetching} onClick={() => void refetch()}>
            Fetch again
          </Button>
        )}
      </div>
      <p className="text-sm text-fg-muted">{afterBuild(process)}</p>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {stopError && <Notice tone="danger">{stopError}</Notice>}
      {data && data.lines.length > 0 && (
        <LogOutput label={`Output of the build of ${process.name}`} lines={data.lines} follow />
      )}
      {data && build && (
        <p className="text-xs text-fg-muted">
          {data.truncated ? `The latest ${data.lines.length} lines` : "Every line"}, read{" "}
          {formatTime(data.readAt)}. The server's journal keeps them as long as its size allows.
        </p>
      )}
    </section>
  );
}

/** What a build that succeeds does to the process. */
function afterBuild(p: Process): string {
  if (p.kind === ProcessKind.SCHEDULED) return "The job's next run uses a build that succeeds.";
  if (p.stopped) return "The process is stopped, and stays so after a build: start it then.";
  return "A build that succeeds restarts the process; one that fails does not.";
}
