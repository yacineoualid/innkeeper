// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Node, NodeRole, NodeService, NodeStatus } from "@innkeeper/api";
import { Button, Dialog, Notice, Rule } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Whether the panel is on it. Without it, there is nobody left to ask, so it cannot be taken out while it is there. */
export const isMain = (node: Node) =>
  node.roles.includes(NodeRole.CONTROL) && node.status === NodeStatus.ONLINE;

/** Takes a server out of the installation. */
export function TakeOut({
  node,
  projects,
  canManage,
}: {
  node: Node;
  /** How many are on it; undefined if that is not known. */
  projects: number | undefined;
  canManage: boolean;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const queries = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const main = isMain(node);

  async function remove() {
    setBusy(true);
    setProblem(undefined);
    try {
      await stepUp(() => createClient(NodeService, transport).removeNode({ id: node.id }));
      setAsking(false);
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Rule
      name="Take it out"
      holds={main ? "It is the main server, and stays" : "It belongs to this installation"}
      action={canManage && !main && <Button onClick={() => setAsking(true)}>Take it out…</Button>}
    >
      {main
        ? "The panel is on it. Other servers can be taken out on their pages."
        : "Nothing on it is changed if you do, but nobody here looks after it any more."}
      <Dialog
        open={asking}
        onOpenChange={(open) => !busy && setAsking(open)}
        title={`Take out ${node.name}`}
        description="It can no longer connect. Nothing on it is changed. To use it again, add it once more, with a new command."
        footer={
          <>
            <Button onClick={() => setAsking(false)} disabled={busy}>
              Keep it
            </Button>
            <Button variant="danger" busy={busy} onClick={() => void remove()}>
              Take it out
            </Button>
          </>
        }
      >
        {(projects ?? 0) > 0 && (
          <Notice tone="warning">
            {projects === 1 ? "One project is" : `${projects} projects are`} on it. Their sites go
            on for as long as the server does, and nobody can change them here any more.
          </Notice>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
      </Dialog>
    </Rule>
  );
}
