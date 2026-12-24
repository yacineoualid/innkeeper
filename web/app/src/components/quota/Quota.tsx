// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetQuotasResponse, NodeService, QuotaService, QuotaState } from "@innkeeper/api";
import { Badge, Button, Card, Dialog, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeQuotas, isWanted, needsRestart, restartLimit } from "../../lib/quota.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Whether a server holds its projects to their disk space (ADR-0031). */
export function QuotaCard({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  /** When the server was told to restart, and which run of it that was. */
  const [restart, setRestart] = useState<{ at: number; boot: string }>();
  const { data, error, isPending } = useQuery(
    QuotaService.method.getQuotas,
    { nodeId },
    {
      refetchInterval: (query) =>
        restart || query.state.data?.state === QuotaState.APPLYING ? 2_000 : 30_000,
      // The panel may be on the server that restarts.
      retry: false,
    },
  );
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();
  const [asking, setAsking] = useState(false);

  // It is back once its agent reports from another run of the server.
  const back = restart !== undefined && data !== undefined && data.boot !== restart.boot;
  useEffect(() => {
    if (!back) return;
    setRestart(undefined);
    void queryClient.invalidateQueries();
  }, [back, queryClient]);

  /** Runs a call, and shows what is wrong with it. It reports whether it went well. */
  async function run(what: string, call: () => Promise<unknown>): Promise<boolean> {
    setBusy(what);
    setProblem(undefined);
    try {
      await stepUp(call);
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
      return false;
    } finally {
      setBusy("");
    }
  }
  async function set(on: boolean) {
    await run("set", () => createClient(QuotaService, transport).setQuotas({ nodeId, on }));
    await queryClient.invalidateQueries();
  }
  async function restartNow() {
    if (!data) return;
    if (
      await run("restart", () => createClient(NodeService, transport).restartNode({ id: nodeId }))
    )
      setRestart({ at: Date.now(), boot: data.boot });
    setAsking(false);
  }

  const title = "Disk limits";
  if (isPending) {
    return (
      <Card title={title}>
        <p className="text-fg-muted">Loading…</p>
      </Card>
    );
  }
  if (!data) {
    return (
      <Card title={title}>
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Card>
    );
  }
  const { label, tone } = restart
    ? { label: "Restarting", tone: "warning" as const }
    : describeQuotas(data.state);
  const wanted = isWanted(data);
  return (
    <Card
      title={title}
      description="With them, no project can take more disk space than it may, nor fill the disk. Without them, one project can stop all the others."
      actions={<Badge tone={tone}>{label}</Badge>}
    >
      <div className="flex flex-col gap-4">
        {restart ? (
          <Restarting since={restart.at} />
        ) : (
          <Explanation data={data} canManage={canManage} />
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
        {canManage && !restart && data.state !== QuotaState.IMPOSSIBLE && (
          <div className="flex flex-wrap gap-3">
            {needsRestart(data.state) && (
              <Button variant="primary" onClick={() => setAsking(true)}>
                Restart the server…
              </Button>
            )}
            <Button
              variant={data.state === QuotaState.OFF ? "primary" : "secondary"}
              busy={busy === "set"}
              disabled={data.state === QuotaState.APPLYING}
              onClick={() => void set(!wanted)}
            >
              {buttonText(data.state, wanted)}
            </Button>
          </div>
        )}
      </div>
      <Dialog
        open={asking}
        onOpenChange={(open) => !open && setAsking(false)}
        title="Restart the server"
        description="Its sites and apps are away until it is back, and so is this panel if it runs there. That usually takes about a minute."
        footer={
          <>
            <Button onClick={() => setAsking(false)} disabled={busy === "restart"}>
              Cancel
            </Button>
            <Button variant="danger" busy={busy === "restart"} onClick={() => void restartNow()}>
              Restart it now
            </Button>
          </>
        }
      />
    </Card>
  );
}

function buttonText(state: QuotaState, wanted: boolean): string {
  switch (state) {
    case QuotaState.RESTART_TO_TURN_ON:
      return "Leave them off after all";
    case QuotaState.RESTART_TO_TURN_OFF:
      return "Leave them on after all";
    default:
      return wanted ? "Turn disk limits off" : "Turn disk limits on";
  }
}

function Explanation({ data, canManage }: { data: GetQuotasResponse; canManage: boolean }) {
  return (
    <>
      {data.lastStart && <Notice tone="danger">{data.lastStart}</Notice>}
      {data.kernelsWithout.length > 0 && (
        <Notice tone="warning">
          {data.kernelsWithout.length === 1 ? "The kernel " : "The kernels "}
          <span className="font-mono">{data.kernelsWithout.join(", ")}</span> cannot limit disk
          space. If the server starts with {data.kernelsWithout.length === 1 ? "it" : "one of them"}
          , it starts without limits.
        </Notice>
      )}
      <State data={data} canManage={canManage} />
    </>
  );
}

function State({ data, canManage }: { data: GetQuotasResponse; canManage: boolean }) {
  switch (data.state) {
    case QuotaState.APPLYING:
      return <p className="text-fg-muted">The server gets ready. This can take a minute or two.</p>;
    case QuotaState.OFF:
      return (
        <p>
          {canManage
            ? "Turning them on takes a restart of the server, which you start here when it suits you. It is easiest while the server is still new."
            : "Somebody who manages the servers can turn them on."}
        </p>
      );
    case QuotaState.RESTART_TO_TURN_ON:
      return <p>The server is ready. The limits hold once it has started again.</p>;
    case QuotaState.RESTART_TO_TURN_OFF:
      return <p>The limits hold until the server starts again.</p>;
    case QuotaState.ON:
      return (
        <>
          <p>
            The kernel holds each project to its disk space, on the{" "}
            {data.fileSystem === "xfs" ? "XFS" : data.fileSystem} file system at{" "}
            <span className="font-mono">{data.mount}</span>. The last part of the disk is for no
            project, with or without a limit of its own, so that the databases and the system can go
            on.
          </p>
          {data.message && (
            <Notice tone="warning">
              {data.message} What is not counted has no limit. The server tries again by itself.
            </Notice>
          )}
        </>
      );
    case QuotaState.IMPOSSIBLE:
      return (
        <Notice tone="info">
          {data.message} Projects on this server cannot be limited, and an alert tells when a disk
          fills up.
        </Notice>
      );
    case QuotaState.FAILED:
      return (
        <Notice tone="danger">
          The server could not get ready: {data.message} It tries again by itself.
        </Notice>
      );
    default:
      return null;
  }
}

function Restarting({ since }: { since: number }) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setLate(true), Math.max(0, since + restartLimit - Date.now()));
    return () => clearTimeout(timer);
  }, [since]);
  return late ? (
    <Notice tone="danger">
      The server has not come back after ten minutes. Look at its console at your provider.
    </Notice>
  ) : (
    <p role="status">
      The server restarts. This page goes on by itself once it is back, usually within a minute or
      two.
    </p>
  );
}
