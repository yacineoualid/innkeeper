// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import {
  type HappeningSchema,
  LatelyActor,
  LatelyKind,
  LatelyService,
  WayBack,
} from "@innkeeper/api";
import { ago, customers, day, hour, minute, night } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { visitor } from "../visitor.ts";

type Happened = MessageInitShape<typeof HappeningSchema>;

const { YOU, PERSON, HOST, PROGRAM } = LatelyActor;
const { SITES, EMAIL, FILES, PEOPLE } = LatelyKind;

/** What happened in the projects of the show house, the last first (ADR-0078). */
const all: Record<string, Happened[]> = {
  "annas-tulips": [
    {
      id: "h1",
      at: ago(69 * minute),
      actor: YOU,
      what: "updated the plugin Contact Form 7 of the site journal",
      brief: "updated journal",
      kind: SITES,
      siteId: "annas-tulips-journal",
      wayBack: WayBack.WORDPRESS,
    },
    {
      id: "h2",
      at: ago(14 * hour),
      since: ago(14 * hour + 16 * minute),
      actor: PERSON,
      name: "Bert Moor",
      what: "changed 4 files of the site shop",
      brief: "changed files of shop",
      more: "All of them in themes/petal",
      kind: FILES,
      siteId: "annas-tulips-shop",
    },
    {
      id: "h3",
      at: ago(18 * hour),
      actor: HOST,
      name: "Nordlicht Hosting",
      what: "looked at this project",
      brief: "looked at your project",
      more: "Because of your question “The shop is slow in the evening”",
      kind: PEOPLE,
    },
    {
      id: "h4",
      at: ago(2 * day + 3 * hour),
      actor: YOU,
      what: "made the mailbox tom@annas-tulips.example",
      brief: "made the mailbox tom",
      kind: EMAIL,
    },
    {
      id: "h5",
      at: ago(3 * day + hour),
      actor: YOU,
      what: "removed the site old-shop",
      brief: "removed the site old-shop",
      kind: SITES,
      wayBack: WayBack.SITE,
      goneSiteId: "annas-tulips-old-shop",
      backUntil: ago(-27 * day),
    },
    {
      id: "h6",
      at: ago(3 * day + 2 * hour),
      actor: YOU,
      what: "asked Bert Moor to help here",
      brief: "asked Bert Moor to help",
      kind: PEOPLE,
    },
    {
      id: "h7",
      at: night(5),
      actor: PROGRAM,
      name: "Stock sync",
      what: "made the database stock",
      brief: "made the database stock",
      kind: FILES,
    },
  ],
  "cafe-lumen": [
    {
      id: "l1",
      at: ago(44 * minute),
      since: ago(52 * minute),
      actor: PERSON,
      name: "Mia Conti",
      what: "changed 2 files of the site website",
      brief: "changed functions.php",
      kind: FILES,
      siteId: "cafe-lumen-website",
      paths: ["sites/website/public/wp-content/themes/bean/functions.php"],
    },
    {
      id: "l2",
      at: ago(80 * minute),
      actor: PERSON,
      name: "Mia Conti",
      what: "came in by FTP",
      brief: "came in by FTP",
      kind: PEOPLE,
    },
  ],
};

const ownerOf = (project: string) => customers.find((c) => c.project === project)?.owner ?? "";

export function happenings(): Made[] {
  return [
    made(LatelyService, {
      listLately: (r) => ({
        happenings: (all[r.accountId] ?? [])
          .filter((h) => !r.kind || h.kind === r.kind)
          .map((h) =>
            // To Jonas, the owner is somebody else.
            h.actor === YOU && visitor() === "jonas"
              ? { ...h, actor: PERSON, name: ownerOf(r.accountId) }
              : h,
          )
          .filter(
            (h) =>
              !r.until ||
              (h.at && "seconds" in h.at && Number(h.at.seconds) * 1000 < timestampMs(r.until)),
          )
          .slice(0, r.limit || 30),
      }),
    }),
  ];
}
