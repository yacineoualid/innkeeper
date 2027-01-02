// SPDX-License-Identifier: AGPL-3.0-only

import { type Node, NodeRole, NodeStatus, type OpenNeed } from "@innkeeper/api";
import { capital, inWords } from "./format.ts";
import { formatBytes, nodeRoles } from "./nodes.ts";

/** What a server does, as people say it. Several roles can be one thing. */
const jobs: { roles: NodeRole[]; name: string }[] = [
  { roles: [NodeRole.CONTROL], name: "the panel" },
  { roles: [NodeRole.WEB], name: "websites" },
  { roles: [NodeRole.DATABASE], name: "databases" },
  { roles: [NodeRole.MAIL_MX, NodeRole.MAIL_STORE, NodeRole.MAIL_OUT], name: "mail" },
  { roles: [NodeRole.DNS], name: "domain names" },
  { roles: [NodeRole.BACKUP], name: "backups" },
  { roles: [NodeRole.BUILD], name: "builds" },
  { roles: [NodeRole.GATEWAY], name: "SSH and webmail" },
  // Each website needs it, so it says something only of a server without any.
  { roles: [NodeRole.EDGE], name: "what answers for sites" },
];

/** Such as "The panel, websites, databases and mail". */
export function jobWords(roles: readonly NodeRole[]): string {
  if (roles.length === 0) return "Nothing yet";
  if (nodeRoles.every((r) => roles.includes(r.role))) return "The panel, and everything else";
  const names = jobs
    .filter((j) => j.roles.some((r) => roles.includes(r)))
    .map((j) => j.name)
    .filter((n, _, all) => n !== "what answers for sites" || all.length === 1);
  const last = names.pop();
  return capital(names.length > 0 ? `${names.join(", ")} and ${last}` : (last ?? ""));
}

/** What somebody wants a new server for. */
export type ServerFor = "sites" | "names" | "each";

export const serversFor: Record<Exclude<ServerFor, "each">, NodeRole[]> = {
  sites: [
    NodeRole.EDGE,
    NodeRole.WEB,
    NodeRole.DATABASE,
    NodeRole.MAIL_MX,
    NodeRole.MAIL_STORE,
    NodeRole.MAIL_OUT,
  ],
  names: [NodeRole.DNS],
};

/** The needs that are about servers, or about one of them. */
export const aboutServers = (needs: readonly OpenNeed[] | undefined, id = "") =>
  (needs ?? []).filter((n) => {
    const at = /^\/console\/servers\/([^/?]+)/.exec(n.link)?.[1];
    return at !== undefined && (id === "" || at === id);
  });

/** How all of them are, in a sentence or two. */
export function howServersAre(nodes: readonly Node[], needs: readonly OpenNeed[]): string {
  const here = nodes.filter((n) => n.status !== NodeStatus.REMOVED);
  const away = here.filter((n) => n.status !== NodeStatus.ONLINE);
  const look = here.filter(
    (n) => n.status === NodeStatus.ONLINE && aboutServers(needs, n.id).length > 0,
  );
  if (here.length === 0) return "";
  const first =
    here.length === 1
      ? away.length === 0
        ? "One server, and it is there."
        : `${here[0]?.name} does not answer.`
      : away.length === 0
        ? here.length === 2
          ? "Both are there."
          : `All ${inWords(here.length).toLowerCase()} are there.`
        : away.length === here.length
          ? "None of them answers."
          : `${capital(inWords(away.length))} of ${inWords(here.length).toLowerCase()} ${away.length === 1 ? "does" : "do"} not answer.`;
  const second =
    look.length === 0
      ? ""
      : look.length === 1
        ? here.length === 1
          ? " It needs a look."
          : ` ${look[0]?.name} needs a look.`
        : ` ${capital(inWords(look.length))} need a look.`;
  return first + second;
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** Such as "16 processors and 64 GiB of memory". */
export function sizeWords(node: Node): string {
  const f = node.facts;
  return [
    f && f.cpus > 0 && plural(f.cpus, "processor", "processors"),
    f && f.memoryBytes > 0n && `${formatBytes(f.memoryBytes)} of memory`,
  ]
    .filter(Boolean)
    .join(" and ");
}

/** How long something lasts that gets less each day, in words that are as rough as it is. */
export function lastsFor(days: number): string {
  if (days < 1) return "within a day";
  if (days < 14)
    return `in about ${plural(Math.round(days), "day", "days").replace(/^\d+/, (n) => inWords(Number(n)).toLowerCase())}`;
  if (days < 60) return `in about ${inWords(Math.round(days / 7)).toLowerCase()} weeks`;
  if (days < 365) return `in about ${inWords(Math.round(days / 30)).toLowerCase()} months`;
  return "not within a year";
}

/** How many requests it takes until one fails, such as "One in 900 failed". */
export function failedWords(requests: number, failed: number): string {
  if (requests <= 0) return "Nobody asked for anything";
  if (failed <= 0) return "None failed";
  const each = requests / failed;
  return each < 2
    ? `${Math.round((failed / requests) * 100)}% failed`
    : `One in ${Math.round(each).toLocaleString("en")} failed`;
}
