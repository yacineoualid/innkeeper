// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MonitorService, type Node, NodeStatus, TimeRange } from "@innkeeper/api";
import { Card, Facts } from "@innkeeper/ui";
import { Check } from "lucide-react";
import { formatDate, formatTime, inWords } from "../../lib/format.ts";
import { serviceName } from "../../lib/monitor.ts";
import { AlertNotices } from "../monitor/Alerts.tsx";
import { ServerNumbers } from "../monitor/ServerNumbers.tsx";
import { Promised } from "./Promised.tsx";

/** How busy and how full a server is, what runs on it, and what it is. */
export function HowItDoes({ node }: { node: Node }) {
  const cpus = node.facts?.cpus ?? 0;
  const removed = node.status === NodeStatus.REMOVED;
  return (
    <>
      <AlertNotices nodeId={node.id} ofProjects />
      <ServerNumbers nodeId={node.id} cpus={cpus} />
      {!removed && (
        <div className="grid items-start gap-4 lg:grid-cols-2">
          <Promised nodeId={node.id} cpus={cpus} />
          <WhatRuns nodeId={node.id} />
        </div>
      )}
      <AboutIt node={node} />
    </>
  );
}

/** The services that the projects on a server need. */
function WhatRuns({ nodeId }: { nodeId: string }) {
  const services = useQuery(MonitorService.method.getServerMetrics, {
    nodeId,
    range: TimeRange.HOUR,
  }).data?.latest?.services;
  if (!services) return null;
  const off = services.filter((s) => !s.running);
  return (
    <Card title="What runs">
      {services.length === 0 ? (
        <p className="text-fg-muted">
          None of what projects need is set up yet. It comes with the first one.
        </p>
      ) : (
        <div className="flex flex-col gap-3">
          {off.length === 0 ? (
            <p className="flex items-center gap-2 font-medium">
              <Check aria-hidden size={18} className="text-success-fg" />
              {services.length === 1
                ? "It runs"
                : `All ${inWords(services.length).toLowerCase()} run`}
            </p>
          ) : (
            <p className="font-medium text-danger-fg">
              {off.length === 1 ? "One of them does not run" : `${off.length} of them do not run`}
            </p>
          )}
          <ul aria-label="Services" className="flex flex-wrap gap-2">
            {services.map((s) => (
              <li
                key={s.service}
                className={`rounded-full px-3 py-1 ${s.running ? "bg-track" : "bg-danger-soft font-medium text-danger-fg"}`}
              >
                {serviceName(s.service)}
                <span className={s.running ? "sr-only" : ""}>
                  {s.running ? ": runs" : " does not run"}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Card>
  );
}

function AboutIt({ node: n }: { node: Node }) {
  const f = n.facts;
  const facts: [string, string][] = [
    [
      "System",
      [
        f?.osName || [f?.osId, f?.osVersion].filter(Boolean).join(" "),
        f?.kernel && `Linux ${f.kernel}`,
        f?.arch,
      ]
        .filter(Boolean)
        .join(", "),
    ],
    ["Its addresses", (f?.addresses.length ? f.addresses : [n.address]).filter(Boolean).join(", ")],
    ["SSH", f?.sshPort ? `Port ${f.sshPort}` : ""],
    ["Here since", n.enrolledAt ? formatDate(n.enrolledAt) : ""],
    ["Removed", n.removedAt ? formatTime(n.removedAt) : ""],
    ["Last heard from", n.lastSeenAt ? formatTime(n.lastSeenAt) : "Never"],
    ["Innkeeper on it", n.agentVersion],
    [
      "Its certificate",
      n.certificateExpiresAt && !n.removedAt
        ? `Renews by itself, good until ${formatDate(n.certificateExpiresAt)}`
        : "",
    ],
  ];
  return (
    <Card title="About it">
      <Facts facts={facts.filter(([, value]) => value !== "")} />
    </Card>
  );
}
