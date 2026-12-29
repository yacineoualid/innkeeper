// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { NodeService, NodeStatus } from "@innkeeper/api";
import { Badge, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeStatus, describeSystem, refreshInterval, roleName } from "../../lib/nodes.ts";
import { FirewallCard } from "../firewall/Firewall.tsx";
import { PrivateNetworks } from "../firewall/PrivateNetworks.tsx";
import { AlertNotices } from "../monitor/Alerts.tsx";
import { ServerNumbers } from "../monitor/ServerNumbers.tsx";
import { QuotaCard } from "../quota/Quota.tsx";
import { VirusScannerCard } from "../scanner/VirusScanner.tsx";
import { FtpCard } from "./FtpCard.tsx";
import { MailServerCard } from "./MailServerCard.tsx";
import { Promised } from "./Promised.tsx";

/** One server: how it does, and what can be reached on it. */
export function ServerPage({ id, canManage }: { id: string; canManage: boolean }) {
  const { data, error, isPending } = useQuery(
    NodeService.method.listNodes,
    { includeRemoved: true },
    { refetchInterval: refreshInterval(0) },
  );
  const back = (
    <Link
      to="/console/servers"
      className="text-sm text-fg-muted underline-offset-4 hover:underline"
    >
      All servers
    </Link>
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const node = data.nodes.find((n) => n.id === id);
  if (!node) {
    return (
      <div className="flex flex-col gap-4">
        {back}
        <Notice tone="warning">There is no such server.</Notice>
      </div>
    );
  }
  const { label, tone } = describeStatus(node.status);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        {back}
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-all">{node.name}</h1>
          <Badge tone={tone}>{label}</Badge>
        </div>
        <p className="text-sm text-fg-muted">
          {[
            node.roles.map(roleName).join(", "),
            describeSystem(node),
            `Last heard from ${formatTime(node.lastSeenAt)}`,
          ]
            .filter(Boolean)
            .join(" · ")}
        </p>
      </div>
      <AlertNotices nodeId={node.id} />
      <ServerNumbers nodeId={node.id} cpus={node.facts?.cpus ?? 0} />
      {node.status !== NodeStatus.REMOVED && (
        <>
          <Promised nodeId={node.id} cpus={node.facts?.cpus ?? 0} />
          <QuotaCard nodeId={node.id} canManage={canManage} />
          <VirusScannerCard nodeId={node.id} canManage={canManage} />
          <MailServerCard nodeId={node.id} canManage={canManage} />
          <FtpCard nodeId={node.id} canManage={canManage} />
          <FirewallCard nodeId={node.id} canManage={canManage} />
          <PrivateNetworks nodeId={node.id} canManage={canManage} />
        </>
      )}
    </div>
  );
}
