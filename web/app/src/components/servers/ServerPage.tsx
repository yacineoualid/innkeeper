// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MonitorService, type Node, NodeService, NodeStatus } from "@innkeeper/api";
import {
  Badge,
  Button,
  Menu,
  MenuItem,
  Notice,
  needButton,
  PageHead,
  Rules,
  Skeleton,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ChevronDown, Server } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { linkOf, useNeeds } from "../../lib/needs.ts";
import { describeStatus, refreshInterval } from "../../lib/nodes.ts";
import { aboutServers, jobWords, sizeWords } from "../../lib/servers.ts";
import { WhoGetsIn } from "../firewall/Firewall.tsx";
import { PageTabs } from "../MainMenu.tsx";
import { FirstNeeds } from "../needs/Needs.tsx";
import { DiskLimits } from "../quota/Quota.tsx";
import { VirusScanner } from "../scanner/VirusScanner.tsx";
import { Ftp } from "./Ftp.tsx";
import { HowItDoes } from "./HowItDoes.tsx";
import { MailNow, MailRules } from "./Mail.tsx";
import { type Restart, useRestart } from "./Restart.tsx";
import { TakeOut } from "./TakeOut.tsx";
import { Websites } from "./Websites.tsx";

/** The parts of a server's page, each with an address of its own. */
export type ServerPart = "how" | "what" | "who";

/** One server: how it does, what it does, and who gets in (ADR-0085). */
export function ServerPage({
  id,
  part,
  canManage,
}: {
  id: string;
  part: ServerPart;
  canManage: boolean;
}) {
  const { data, error, isPending } = useQuery(
    NodeService.method.listNodes,
    { includeRemoved: true },
    { refetchInterval: refreshInterval(0) },
  );
  const back = <Link to="/console/servers">Servers</Link>;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <Skeleton className="h-64" />;
  const node = data.nodes.find((n) => n.id === id);
  if (!node) {
    return (
      <PageHead title="There is no such server" back={back}>
        It may have been removed a long time ago.
      </PageHead>
    );
  }
  return <One key={node.id} node={node} part={part} canManage={canManage} back={back} />;
}

function One({
  node,
  part,
  canManage,
  back,
}: {
  node: Node;
  part: ServerPart;
  canManage: boolean;
  back: React.ReactNode;
}) {
  const needs = aboutServers(useNeeds().data?.needs, node.id);
  const restart = useRestart(node.id, node.name);
  const removed = node.status === NodeStatus.REMOVED;
  const { label, tone } = describeStatus(node.status);
  const problems = node.facts?.problems ?? [];
  const at = `/console/servers/${node.id}`;
  const size = sizeWords(node);
  // Of one that is gone, there is only what it did.
  const shown = removed ? "how" : part;
  const here = { how: at, what: `${at}/work`, who: `${at}/ports` }[shown];
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title={node.name}
        back={back}
        status={<Badge tone={tone}>{label}</Badge>}
        actions={
          canManage &&
          !removed && (
            <Menu
              align="end"
              trigger={
                <Button>
                  More
                  <ChevronDown aria-hidden size={16} />
                </Button>
              }
            >
              <MenuItem
                disabled={restart.goesOn || node.status !== NodeStatus.ONLINE}
                onSelect={restart.ask}
              >
                Restart it…
              </MenuItem>
            </Menu>
          )
        }
      >
        {jobWords(node.roles)}.{size && ` ${size}.`}
      </PageHead>
      {restart.says}
      {!removed && problems.length > 0 && (
        <Notice tone="warning" title="It lacks something">
          <ul className="list-disc ps-5">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Notice>
      )}
      <FirstNeeds
        needs={needs}
        all="/console/needs"
        settle={(n) =>
          // What can be settled here is, and a button that leads to this very page helps nobody.
          n.id.startsWith("advice:restart:")
            ? canManage && (
                <button
                  type="button"
                  className={needButton}
                  disabled={restart.goesOn}
                  onClick={restart.ask}
                >
                  Restart it…
                </button>
              )
            : linkOf(n.link).to === here
              ? false
              : undefined
        }
      />
      {!removed && (
        <PageTabs
          entry={{
            label: node.name,
            icon: Server,
            to: at,
            tabs: [
              { label: "How it does", to: at },
              { label: "What it does", to: `${at}/work` },
              { label: "Who gets in", to: `${at}/ports` },
            ],
          }}
          open={here}
        />
      )}
      {shown === "how" && <HowItDoes node={node} />}
      {shown === "what" && <WhatItDoes node={node} canManage={canManage} restart={restart} />}
      {shown === "who" && <WhoGetsIn nodeId={node.id} canManage={canManage} />}
    </div>
  );
}

/** What was set up once, each in a sentence. */
function WhatItDoes({
  node,
  canManage,
  restart,
}: {
  node: Node;
  canManage: boolean;
  restart: Restart;
}) {
  const projects = useQuery(
    MonitorService.method.listServerLoads,
    {},
    { retry: false },
  ).data?.servers.find((l) => l.nodeId === node.id)?.projects;
  const same = { nodeId: node.id, canManage };
  return (
    <>
      <Rules label="What it does">
        {node.edge && <Websites edge={node.edge} />}
        <MailRules {...same} />
        <Ftp {...same} />
        <DiskLimits {...same} restart={restart} />
        <VirusScanner {...same} />
        <TakeOut node={node} projects={projects} canManage={canManage} />
      </Rules>
      <MailNow {...same} />
    </>
  );
}
