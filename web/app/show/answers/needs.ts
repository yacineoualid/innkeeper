// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import {
  MonitorService,
  NeedService,
  NeedUrgency,
  OpenNeedKind,
  type OpenNeedSchema,
} from "@innkeeper/api";
import { ago, busy, customers, day, dayIn, GB, hour, MB, minute, servers } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { asCustomer, visitor } from "../visitor.ts";
import { down } from "./hosting.ts";
import { open } from "./support.ts";

type Waits = MessageInitShape<typeof OpenNeedSchema>;

const { NOW, TODAY, SOON } = NeedUrgency;

/** What waits for Jonas, who runs the host. The tickets go once they have an answer. */
function forTheHost(): Waits[] {
  const [first, ...more] = open();
  const tickets: Waits[] = first
    ? [
        {
          id: "tickets",
          kind: OpenNeedKind.TICKET,
          urgency: NOW,
          title: more.length
            ? `${more.length + 1} customers wait for an answer`
            : "A customer waits for an answer",
          why: `${more.length ? "The first one is " : ""}${first.askedBy} of ${first.customerName}: “${first.subject}”`,
          action: "Answer",
          link: more.length ? "/console/support" : `/console/support/${first.id}`,
          count: more.length + 1,
          since: first.since,
        },
      ]
    : [];
  const broken: Waits[] = [
    {
      id: "site:cafe-lumen.example",
      kind: OpenNeedKind.SITE,
      urgency: NOW,
      title: "cafe-lumen.example does not work",
      why: "It answered 500 (Internal Server Error).",
      action: "Look at it",
      link: "/panel/projects/cafe-lumen/sites",
      since: ago(41 * minute),
    },
  ];
  return [
    ...(down.has("cafe-lumen-website") ? broken : []),
    ...tickets,
    {
      id: "order",
      kind: OpenNeedKind.ORDER,
      urgency: TODAY,
      title: "An order waits for your word",
      why: "Theo Marsh: Medium, €120.00. The third one from the same place in an hour.",
      action: "Look at it",
      link: "/console/sales/shop",
      since: ago(2 * hour),
    },
    {
      id: "bill",
      kind: OpenNeedKind.BILL,
      urgency: TODAY,
      title: "Studio Kern could not be billed",
      why: "Large has no price in francs.",
      action: "Look at it",
      link: "/console/sales/renewals",
      since: ago(9 * hour),
    },
    {
      id: "advice:restart:fra-1",
      kind: OpenNeedKind.SERVER,
      urgency: TODAY,
      title: "fra-1 waits for a restart",
      why: "An update of its system holds only after that. Its projects are away for about two minutes.",
      action: "Look at it",
      link: "/console/servers/fra-1",
      since: ago(day),
    },
    {
      id: "low",
      kind: OpenNeedKind.DOMAIN,
      urgency: SOON,
      title: "Your money at Openprovider runs low",
      why: "€31.20 are there. 7 domains renew within a month: €84.50.",
      action: "Look at it",
      link: "/console/sales/domains",
      until: ago(-6 * day),
    },
    {
      id: "disk",
      kind: OpenNeedKind.DISK,
      urgency: SOON,
      title: "fra-2 fills up",
      why: "88% now, and 1.3% more each day.",
      action: "What helps",
      link: "/console/servers/fra-2/disk?path=%2F",
      until: ago(-9 * day),
    },
    {
      id: "cards",
      kind: OpenNeedKind.CARD,
      urgency: SOON,
      title: "The cards of 4 customers run out before the next bill",
      why: "Harbour Books, Olive and Salt, Weingut Hall, and 1 more.",
      action: "Look at them",
      link: "/console/customers",
      count: 4,
      until: dayIn(14),
    },
    {
      id: "passkey",
      kind: OpenNeedKind.SECURITY,
      urgency: TODAY,
      title: "Mira Holt has one passkey only",
      why: "If it is lost, somebody has to let them in.",
      action: "Look at it",
      link: "/console/staff",
      awayUntil: ago(-5 * day),
    },
  ];
}

/** And for a customer: Luca's site does not work, and Anna's card runs out. */
function forCustomer(): Waits[] {
  const c = asCustomer();
  const broken = (project: string, name: string, minutes: number) =>
    down.has(`${project}-${name}`) ? [site(project, name, minutes)] : [];
  if (c?.id === "cafe-lumen") return broken(c.project, "website", 41);
  if (c?.id === "studio-kern") return broken(c.project, "vogel-fotografie", 19);
  return c?.id === "annas-tulips" ? [card] : [];
}

const site = (project: string, name: string, minutes: number): Waits => ({
  id: `site:${name}`,
  kind: OpenNeedKind.SITE,
  urgency: NOW,
  title: `${name} does not work`,
  why: "It answered 500 (Internal Server Error).",
  action: "Look at it",
  link: `/panel/projects/${project}/sites/${name}`,
  since: ago(minutes * minute),
});

const card: Waits = {
  id: "card",
  kind: OpenNeedKind.CARD,
  urgency: SOON,
  title: "Your card ending in 4242 runs out",
  why: "The next bill comes after that.",
  action: "Give another one",
  link: "/panel/bills",
  until: dayIn(14),
};

export function needs(): Made[] {
  const away = new Map<string, Timestamp | undefined>();
  return [
    made(NeedService, {
      listNeeds: () => ({
        needs: (visitor() === "jonas" ? forTheHost() : forCustomer())
          .map((n) => ({
            count: 1,
            ...n,
            ...(away.has(n.id ?? "") && { awayUntil: away.get(n.id ?? "") }),
          }))
          .sort((a, b) => Number(!!a.awayUntil) - Number(!!b.awayUntil)),
      }),
      putNeedAway: (r) => {
        away.set(r.id, r.until);
        return {};
      },
      bringNeedBack: (r) => {
        away.set(r.id, undefined);
        return {};
      },
    }),
    made(MonitorService, {
      forecastDisk: (r) => {
        const server = servers.find((s) => s.id === r.nodeId);
        if (!server) return {};
        const size = BigInt(server.disk) * GB;
        if (server.id !== "fra-2") {
          const used = ((busy[server.id]?.[2] ?? 40) * server.disk) / 100;
          const each = server.id === "fra-1" ? 3.2 : 0.4;
          const bytes = (gb: number) => BigInt(Math.round(gb * 1024)) * MB;
          return {
            sizeBytes: size,
            usedBytes: bytes(used),
            bytesEachDay: bytes(each),
            days: Array.from({ length: 15 }, (_, i) => ({
              at: ago((14 - i) * day),
              usedBytes: bytes(used - (14 - i) * each),
            })),
          };
        }
        // A little more on some days than on others.
        const share = (back: number) => 0.88 - back * 0.0127 + 0.003 * Math.sin(back * 1.9);
        const grew: [string, bigint, bigint][] = [
          ["Radio Quer", 33n, 0n],
          ["Lab Forty", 19n, 0n],
          ["Olive and Salt", 6n, 20n],
        ];
        return {
          sizeBytes: size,
          usedBytes: BigInt(Math.round(Number(size) * 0.88)),
          bytesEachDay: BigInt(Math.round(Number(size) * 0.0127)),
          fullAt: ago(-9 * day),
          days: Array.from({ length: 15 }, (_, i) => ({
            at: ago((14 - i) * day),
            usedBytes: BigInt(Math.round(Number(size) * (i === 14 ? 0.88 : share(14 - i)))),
          })),
          projects: grew.map(([name, more, limit]) => {
            const c = customers.find((x) => x.name === name);
            return {
              accountId: c?.project,
              project: c?.project,
              customerId: c?.id,
              customerName: name,
              usedBytes: BigInt(c?.usedMb ?? 0) * (GB / 1024n),
              limitBytes: (limit || 80n) * GB,
              grewBytes: more * GB,
            };
          }),
        };
      },
    }),
  ];
}
