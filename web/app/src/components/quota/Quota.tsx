// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetQuotasResponse, QuotaService, QuotaState } from "@innkeeper/api";
import { Button, Dialog, Notice, Rule, Skeleton } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { isWanted, needsRestart } from "../../lib/quota.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import type { Restart } from "../servers/Restart.tsx";

/** Whether a server holds its projects to their disk space (ADR-0031). */
export function DiskLimits({
  nodeId,
  canManage,
  restart,
}: {
  nodeId: string;
  canManage: boolean;
  /** Turning them on or off takes one. */
  restart: Restart;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  const { data, error } = useQuery(
    QuotaService.method.getQuotas,
    { nodeId },
    {
      refetchInterval: (query) =>
        query.state.data?.state === QuotaState.APPLYING ? 2_000 : 30_000,
      retry: false,
    },
  );
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [open, setOpen] = useState(false);

  async function set(on: boolean) {
    setBusy(true);
    setProblem(undefined);
    try {
      await stepUp(() => createClient(QuotaService, transport).setQuotas({ nodeId, on }));
      await queryClient.invalidateQueries();
      setOpen(false);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const name = "Disk limits";
  if (!data) {
    return (
      <Rule
        name={name}
        holds={error ? "It does not say" : <Skeleton className="h-6 w-56 max-w-full" />}
      >
        {error && !restart.goesOn && errorMessage(error)}
      </Rule>
    );
  }
  const wanted = isWanted(data);
  const may = canManage && !restart.goesOn && data.state !== QuotaState.IMPOSSIBLE;
  return (
    <Rule
      name={name}
      holds={holds[data.state] ?? "It does not say"}
      action={
        may &&
        (data.state === QuotaState.ON ? (
          <Button onClick={() => setOpen(true)}>Change…</Button>
        ) : (
          <div className="flex flex-wrap gap-2.5">
            {needsRestart(data.state) && <Button onClick={restart.ask}>Restart the server…</Button>}
            <Button
              variant={needsRestart(data.state) ? "ghost" : "secondary"}
              busy={busy}
              disabled={data.state === QuotaState.APPLYING}
              onClick={() => void set(!wanted)}
            >
              {buttonText(data.state, wanted)}
            </Button>
          </div>
        ))
      }
    >
      <div className="flex flex-col gap-3">
        <Meaning data={data} canManage={canManage} />
        {problem && !open && <Notice tone="danger">{problem}</Notice>}
      </div>
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title="Disk limits"
        description="With them, no project can take more disk space than it may, nor fill the disk. Without them, one project can stop all the others."
        footer={
          <>
            <Button onClick={() => setOpen(false)} disabled={busy}>
              Leave them on
            </Button>
            <Button variant="danger" busy={busy} onClick={() => void set(false)}>
              Turn disk limits off
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3 text-sm">
          <p>
            The kernel holds each project to its disk space, on the{" "}
            {data.fileSystem === "xfs" ? "XFS" : data.fileSystem} file system at{" "}
            <span className="font-mono">{data.mount}</span>. The last part of the disk is for no
            project, with or without a limit of its own, so that the databases and the system can go
            on.
          </p>
          <p>Turning them off takes a restart of the server.</p>
          {problem && <Notice tone="danger">{problem}</Notice>}
        </div>
      </Dialog>
    </Rule>
  );
}

const holds: Partial<Record<QuotaState, string>> = {
  [QuotaState.APPLYING]: "The server gets ready",
  [QuotaState.OFF]: "Nothing holds projects to their disk space",
  [QuotaState.RESTART_TO_TURN_ON]: "They hold once the server has restarted",
  [QuotaState.ON]: "No project takes more than it may",
  [QuotaState.RESTART_TO_TURN_OFF]: "They hold until the server restarts",
  [QuotaState.IMPOSSIBLE]: "They are not possible here",
  [QuotaState.FAILED]: "The server could not get ready",
};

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

function Meaning({ data, canManage }: { data: GetQuotasResponse; canManage: boolean }) {
  return (
    <>
      <p>{meaning(data, canManage)}</p>
      {data.lastStart && <Notice tone="danger">{data.lastStart}</Notice>}
      {data.kernelsWithout.length > 0 && (
        <Notice tone="warning">
          {data.kernelsWithout.length === 1 ? "The kernel " : "The kernels "}
          <span className="font-mono">{data.kernelsWithout.join(", ")}</span> cannot limit disk
          space. If the server starts with {data.kernelsWithout.length === 1 ? "it" : "one of them"}
          , it starts without limits.
        </Notice>
      )}
      {data.state === QuotaState.ON && data.message && (
        <Notice tone="warning">
          {data.message} What is not counted has no limit. The server tries again by itself.
        </Notice>
      )}
    </>
  );
}

function meaning(data: GetQuotasResponse, canManage: boolean): string {
  switch (data.state) {
    case QuotaState.APPLYING:
      return "This can take a minute or two.";
    case QuotaState.OFF:
      return `One project can fill the disk for all others. ${
        canManage
          ? "Turning them on takes a restart, which you start here when it suits you. It is easiest while the server is still new."
          : "Somebody who manages the servers can turn them on."
      }`;
    case QuotaState.RESTART_TO_TURN_ON:
    case QuotaState.RESTART_TO_TURN_OFF:
      return "The server is ready for that.";
    case QuotaState.ON:
      return "So that one cannot fill the disk for all others.";
    case QuotaState.IMPOSSIBLE:
      return `${data.message} An alert tells when a disk fills up.`;
    case QuotaState.FAILED:
      return `${data.message} It tries again by itself.`;
    default:
      return "";
  }
}
