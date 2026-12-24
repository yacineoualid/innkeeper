// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Node, NodeService, NodeStatus } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeStatus, describeSystem, refreshInterval, roleName } from "../../lib/nodes.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { EdgeSummary } from "./EdgeSummary.tsx";

/** The installation's servers, with removal for managers. */
export function ServerList({ canManage }: { canManage: boolean }) {
  const [showRemoved, setShowRemoved] = useState(false);
  // The same query as the join tokens card, so it costs no extra request.
  const openTokens = useQuery(NodeService.method.listJoinTokens).data?.joinTokens.length ?? 0;
  const { data, error, isPending, isRefetching, refetch } = useQuery(
    NodeService.method.listNodes,
    { includeRemoved: showRemoved },
    { refetchInterval: refreshInterval(openTokens) },
  );
  const nodes = data?.nodes ?? [];

  return (
    <Card title="Servers">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <Checkbox
            label="Show removed servers"
            checked={showRemoved}
            onChange={(e) => setShowRemoved(e.target.checked)}
          />
          <Button busy={isRefetching} onClick={() => void refetch()}>
            {!isRefetching && <RefreshCw aria-hidden size={14} />}
            Refresh
          </Button>
        </div>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && nodes.length === 0 && (
          <p className="text-fg-muted">
            No servers yet.{canManage && " Add one with a join token below."}
          </p>
        )}
        {nodes.length > 0 && (
          <ul aria-label="Servers" className="divide-y divide-line">
            {nodes.map((n) => (
              <ServerItem key={n.id} node={n} canManage={canManage} onChange={refetch} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function ServerItem({
  node,
  canManage,
  onChange,
}: {
  node: Node;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone } = describeStatus(node.status);
  const removed = node.status === NodeStatus.REMOVED;
  const system = describeSystem(node);
  const problems = node.facts?.problems ?? [];

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      const nodes = createClient(NodeService, transport);
      await stepUp(() => nodes.removeNode({ id: node.id }));
      setConfirming(false);
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <Link
            to="/console/servers/$serverId"
            params={{ serverId: node.id }}
            className="font-medium break-words underline-offset-4 hover:underline"
          >
            {node.name}
          </Link>
          <p className="text-xs text-fg-muted">
            {node.roles.length > 0 ? node.roles.map(roleName).join(", ") : "No roles"}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Badge tone={tone}>{label}</Badge>
          {canManage &&
            !removed &&
            (confirming ? (
              <>
                <Button variant="danger" busy={busy} onClick={() => void remove()}>
                  Remove {node.name}
                </Button>
                <Button onClick={() => setConfirming(false)} disabled={busy}>
                  Keep
                </Button>
              </>
            ) : (
              <Button onClick={() => setConfirming(true)} aria-label={`Remove ${node.name}`}>
                Remove
              </Button>
            ))}
        </div>
      </div>
      {system && <p className="text-sm">{system}</p>}
      <p className="text-xs text-fg-muted">{timeline(node)}</p>
      {problems.length > 0 && !removed && (
        <Notice tone="warning">
          <p>This server does not meet every requirement:</p>
          <ul className="list-disc ps-5">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Notice>
      )}
      {node.edge && !removed && <EdgeSummary edge={node.edge} server={node.name} />}
      {confirming && (
        <p className="text-sm text-fg-muted">
          The server will no longer be able to connect. Nothing on it is changed. To use it again,
          join it with a new token.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/** When the server joined, was last heard from and more, in one line. */
function timeline(node: Node): string {
  const parts = [`Joined ${formatTime(node.enrolledAt)}`];
  if (node.status === NodeStatus.REMOVED) {
    parts.push(`Removed ${formatTime(node.removedAt)}`);
  } else {
    parts.push(`Last heard from ${formatTime(node.lastSeenAt)}`);
  }
  if (node.agentVersion) parts.push(`Agent ${node.agentVersion}`);
  if (node.address) parts.push(`From ${node.address}`);
  if (node.status !== NodeStatus.REMOVED) {
    parts.push(`Certificate valid until ${formatTime(node.certificateExpiresAt)}`);
  }
  return parts.join(" · ");
}
