// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { NodeService, QuotaService } from "@innkeeper/api";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { restartLimit } from "../../lib/quota.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

export interface Restart {
  /** It was told to, and is not back yet. */
  goesOn: boolean;
  /** Asks whether it shall. */
  ask: () => void;
  /** What there is to say meanwhile, and the question. */
  says: ReactNode;
}

/** Restarts a server, and says when it is back: its agent reports from another run of it then. */
export function useRestart(nodeId: string, name: string): Restart {
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  /** When the server was told to, and which run of it that was. */
  const [told, setTold] = useState<{ at: number; boot: string }>();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const { data } = useQuery(
    QuotaService.method.getQuotas,
    { nodeId },
    // The panel may be on the server that restarts.
    { refetchInterval: told ? 2_000 : 30_000, retry: false },
  );
  const back = told !== undefined && data !== undefined && data.boot !== told.boot;
  useEffect(() => {
    if (!back) return;
    setTold(undefined);
    void queries.invalidateQueries();
  }, [back, queries]);

  async function restart() {
    setBusy(true);
    setProblem(undefined);
    try {
      await stepUp(() => createClient(NodeService, transport).restartNode({ id: nodeId }));
      setTold({ at: Date.now(), boot: data?.boot ?? "" });
      setAsking(false);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return {
    goesOn: told !== undefined,
    ask: () => setAsking(true),
    says: (
      <>
        {told && <Restarting since={told.at} name={name} />}
        <Dialog
          open={asking}
          onOpenChange={(open) => !open && setAsking(false)}
          title="Restart the server"
          description="Its sites and apps are away until it is back, and so is this panel if it runs there. That usually takes about a minute."
          footer={
            <>
              <Button onClick={() => setAsking(false)} disabled={busy}>
                Cancel
              </Button>
              <Button variant="danger" busy={busy} onClick={() => void restart()}>
                Restart it now
              </Button>
            </>
          }
        >
          {problem && <Notice tone="danger">{problem}</Notice>}
        </Dialog>
      </>
    ),
  };
}

function Restarting({ since, name }: { since: number; name: string }) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setLate(true), Math.max(0, since + restartLimit - Date.now()));
    return () => clearTimeout(timer);
  }, [since]);
  return late ? (
    <Notice tone="danger">
      {name} has not come back after ten minutes. Look at its console at your provider.
    </Notice>
  ) : (
    <Notice tone="info" title="The server restarts">
      This page goes on by itself once it is back, usually within a minute or two.
    </Notice>
  );
}
