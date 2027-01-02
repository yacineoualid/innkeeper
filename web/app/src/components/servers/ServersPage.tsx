// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type JoinToken,
  MonitorService,
  type Node,
  NodeService,
  NodeStatus,
  type OpenNeed,
  type ServerLoad,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  EmptyState,
  Notice,
  PageHead,
  Thing,
  Things,
  textLink,
  thingLink,
  Used,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Plus, Server } from "lucide-react";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime, inWords } from "../../lib/format.ts";
import { formatShare, formatSize } from "../../lib/monitor.ts";
import { useNeeds, waiting } from "../../lib/needs.ts";
import { describeStatus, refreshInterval } from "../../lib/nodes.ts";
import { fullestDisk } from "../../lib/overview.ts";
import { aboutServers, howServersAre, jobWords } from "../../lib/servers.ts";
import { useWide } from "../../lib/wide.ts";
import { FirstNeeds } from "../needs/Needs.tsx";
import { AddServer } from "./AddServer.tsx";

/** The servers, one line each: what it does, and how busy and how full it is (ADR-0085). */
export function ServersPage({ canManage }: { canManage: boolean }) {
  const [adds, setAdds] = useState(false);
  const [all, setAll] = useState(false);
  const tokens = useQuery(
    NodeService.method.listJoinTokens,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.joinTokens.length ?? 0) },
  );
  const awaited = tokens.data?.joinTokens ?? [];
  const { data, error, isPending } = useQuery(
    NodeService.method.listNodes,
    { includeRemoved: true },
    { refetchInterval: refreshInterval(awaited.length) },
  );
  const loads = useQuery(
    MonitorService.method.listServerLoads,
    {},
    { refetchInterval: 60_000, retry: false },
  ).data;
  const needs = aboutServers(useNeeds().data?.needs);
  const wide = useWide();
  useAsked("server", () => setAdds(true), canManage);

  const gone = data?.nodes.filter((n) => n.status === NodeStatus.REMOVED) ?? [];
  const here = data?.nodes.filter((n) => n.status !== NodeStatus.REMOVED) ?? [];
  const by = new Map(loads?.servers.map((l) => [l.nodeId, l]));
  const rows = (all ? [...here, ...gone] : here).map((node) => ({
    node,
    load: node.status === NodeStatus.ONLINE ? by.get(node.id) : undefined,
    sites: by.get(node.id)?.sites,
    needs: aboutServers(waiting(needs), node.id),
  }));
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Servers"
        actions={
          canManage && (
            <Button variant="primary" onClick={() => setAdds(true)}>
              <Plus aria-hidden size={16} />
              Add a server
            </Button>
          )
        }
      >
        {data && howServersAre(data.nodes, waiting(needs))}
      </PageHead>
      <FirstNeeds needs={needs} all="/console/needs" />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && here.length === 0 && (
        <EmptyState icon={<Server size={28} />} title="No servers yet">
          {canManage
            ? "Add the first one. It takes a command on the new server, and a minute."
            : "Somebody who manages the servers can add one."}
        </EmptyState>
      )}
      {rows.length > 0 && (wide ? <Table rows={rows} /> : <List rows={rows} />)}
      {tokens.error && <Notice tone="danger">{errorMessage(tokens.error)}</Notice>}
      {awaited.length > 0 && (
        <Awaited tokens={awaited} canManage={canManage} onChange={tokens.refetch} />
      )}
      {data && data.nodes.length > 0 && (
        <p className="text-sm text-fg-muted">
          A server counts as there as long as it was heard from in the last 90 seconds.{" "}
          {gone.length > 0 && (
            <button type="button" onClick={() => setAll(!all)} className={textLink}>
              {all ? "Hide" : "Show"}{" "}
              {gone.length === 1
                ? "the one that was removed"
                : `the ${inWords(gone.length).toLowerCase()} that were removed`}
            </button>
          )}
        </p>
      )}
      {adds && (
        <AddServer
          here={data?.nodes ?? []}
          onClose={() => setAdds(false)}
          onCreated={() => void tokens.refetch()}
        />
      )}
    </div>
  );
}

interface Row {
  node: Node;
  /** What it does now; of one that does not answer, nothing is known. */
  load: ServerLoad | undefined;
  sites: number | undefined;
  needs: OpenNeed[];
}

/** From here on, a disk is red. */
const nearlyFull = 0.85;

function Dot({ row: { node, needs } }: { row: Row }) {
  const removed = node.status === NodeStatus.REMOVED;
  const up = node.status === NodeStatus.ONLINE;
  return (
    <span
      aria-hidden
      className={`inline-block size-2.5 shrink-0 rounded-full ${
        removed
          ? "bg-line-strong"
          : !up
            ? "bg-danger-fg"
            : needs.length > 0
              ? "bg-lamp"
              : "bg-success-fg"
      }`}
    />
  );
}

/** What is to say of it besides what it does: that it is not there, or lacks something. */
function State({ node }: { node: Node }) {
  const { label, tone } = describeStatus(node.status);
  if (node.status !== NodeStatus.ONLINE) return <Badge tone={tone}>{label}</Badge>;
  return (node.facts?.problems.length ?? 0) > 0 ? (
    <Badge tone="warning">Lacks something</Badge>
  ) : null;
}

function Processors({ row: { node, load } }: { row: Row }) {
  return load?.state ? (
    <Used
      label={`Processors of ${node.name}`}
      value={load.cpu}
      max={1}
      words={formatShare(load.cpu)}
    />
  ) : (
    <Unknown />
  );
}

function Memory({ row: { node, load } }: { row: Row }) {
  return load?.state ? (
    <Used
      label={`Memory of ${node.name}`}
      value={Number(load.state.memoryUsed)}
      max={Number(load.state.memoryTotal)}
      format={formatSize}
    />
  ) : (
    <Unknown />
  );
}

function Disk({ row: { node, load } }: { row: Row }) {
  const disk = load && fullestDisk(load);
  return disk ? (
    <Used
      label={`Disk ${disk.path} of ${node.name}`}
      value={Number(disk.usedBytes)}
      max={Number(disk.sizeBytes)}
      format={formatSize}
      nearly={nearlyFull}
    />
  ) : (
    <Unknown />
  );
}

const Unknown = () => <span className="text-fg-muted">Not known</span>;

const system = (node: Node) =>
  (
    node.facts?.osName || [node.facts?.osId, node.facts?.osVersion].filter(Boolean).join(" ")
  ).replace(/ LTS$/, "");

function Table({ rows }: { rows: Row[] }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Servers</caption>
        <thead>
          <tr>
            {["Server", "Sites", "Processors", "Memory", "Disk", "System"].map((h) => (
              <th
                key={h}
                scope="col"
                className={`py-2.5 pe-5 font-medium whitespace-nowrap text-fg-muted last:pe-0 ${h === "Sites" ? "text-end" : "text-start"}`}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {rows.map((row) => (
            <tr key={row.node.id}>
              <th scope="row" className="py-2.5 pe-5 text-start font-normal">
                <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                  <Dot row={row} />
                  <Link
                    to="/console/servers/$serverId"
                    params={{ serverId: row.node.id }}
                    className="font-semibold underline underline-offset-4 [overflow-wrap:anywhere]"
                  >
                    {row.node.name}
                  </Link>
                  <State node={row.node} />
                </span>
                <span className="text-fg-muted">{jobWords(row.node.roles)}</span>
              </th>
              <td className="py-2.5 pe-5 text-end tabular-nums">{row.sites ?? ""}</td>
              <td className="w-1/7 min-w-28 py-2.5 pe-5">
                <Processors row={row} />
              </td>
              <td className="w-1/6 min-w-36 py-2.5 pe-5">
                <Memory row={row} />
              </td>
              <td className="w-1/6 min-w-36 py-2.5 pe-5">
                <Disk row={row} />
              </td>
              <td className="py-2.5 whitespace-nowrap">
                <span>{system(row.node)}</span>
                {(row.node.facts?.cpus ?? 0) > 0 && (
                  <span className="block text-fg-muted">
                    {row.node.facts?.cpus} {row.node.facts?.cpus === 1 ? "processor" : "processors"}
                  </span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** On a phone, the three bars stand below the name. */
function List({ rows }: { rows: Row[] }) {
  return (
    <Things label="Servers">
      {rows.map((row) => (
        <Thing
          key={row.node.id}
          title={
            <>
              <Dot row={row} />
              <Link
                to="/console/servers/$serverId"
                params={{ serverId: row.node.id }}
                className={thingLink}
              >
                {row.node.name}
              </Link>
            </>
          }
          status={<State node={row.node} />}
          opens
        >
          <span>
            {[
              jobWords(row.node.roles),
              row.sites !== undefined && `${row.sites} ${row.sites === 1 ? "site" : "sites"}`,
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
          {row.load?.state && <Three load={row.load} name={row.node.name} />}
        </Thing>
      ))}
    </Things>
  );
}

function Three({ load, name }: { load: ServerLoad; name: string }) {
  const disk = fullestDisk(load);
  const memory = load.state
    ? Number(load.state.memoryUsed) / Math.max(Number(load.state.memoryTotal), 1)
    : 0;
  const full = disk ? Number(disk.usedBytes) / Math.max(Number(disk.sizeBytes), 1) : 0;
  const bar = (label: string, share: number, nearly?: number) => (
    <Used
      label={`${label} of ${name}`}
      value={share}
      max={1}
      words={`${label} ${formatShare(share)}`}
      nearly={nearly}
    />
  );
  return (
    <span className="mt-2 grid grid-cols-3 gap-3 text-fg">
      {bar("CPU", load.cpu)}
      {bar("RAM", memory)}
      {disk && bar("Disk", full, nearlyFull)}
    </span>
  );
}

/** Servers that somebody has the command for, and that have not called yet. */
function Awaited({
  tokens,
  canManage,
  onChange,
}: {
  tokens: JoinToken[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();
  async function cancel(id: string) {
    setBusy(id);
    setProblem(undefined);
    try {
      await createClient(NodeService, transport).cancelJoinToken({ id });
      await onChange();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <section aria-label="Servers that are awaited" className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold">Awaited</h2>
      {problem && <Notice tone="danger">{problem}</Notice>}
      <Things label="Servers that are awaited">
        {tokens.map((t) => (
          <Thing
            key={t.id}
            icon={<Server size={20} />}
            quiet
            title={<span className="font-semibold">A new server has not called yet</span>}
            actions={
              canManage && (
                <Button
                  size="sm"
                  busy={busy === t.id}
                  disabled={busy !== ""}
                  onClick={() => void cancel(t.id)}
                  aria-label={`Take it back: the command from ${formatTime(t.createdAt)}`}
                >
                  Take it back
                </Button>
              )
            }
          >
            {jobWords(t.roles)}. Its command works until {formatTime(t.expiresAt)}, and is from{" "}
            {t.createdByName || "root on the server"}.
          </Thing>
        ))}
      </Things>
    </section>
  );
}
