// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  ComparisonState,
  ComparisonWord,
  DomainPlace,
  MovePart,
  type MoveSchema,
  MoveService,
  MoveStand,
  MoveState,
  MoveWord,
  OldAccountNoteKind,
  OldServerService,
  PageDifference,
  SwitchJob,
  SwitchService,
  SwitchState,
} from "@innkeeper/api";
import { ago, customers, day, GB, hour, MB, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

const host = "server1.oldhost.example";

type OneMove = Exclude<MessageInitShape<typeof MoveSchema>, { $typeName: unknown }>;

const move = (user: string, domain: string, more: OneMove): OneMove => ({
  id: user,
  nodeId: "hel-1",
  archive: user,
  accountName: user,
  domain,
  projectId: user,
  projectName: user.slice(0, 12),
  oldServerId: "old",
  oldServerHost: host,
  createdAt: ago(3 * day),
  startedAt: ago(7 * hour),
  fetchedAt: ago(6 * hour),
  ...more,
});

const same = {
  state: ComparisonState.COMPARED,
  word: ComparisonWord.SAME,
  endedAt: ago(5 * hour),
};

/** The eight that Jonas sees first; the others are like them. */
const first: { user: string; domain: string; gb: number; move?: OneMove; decide?: string }[] = [
  {
    user: "marinaweb",
    domain: "marina-sailing.example",
    gb: 4.2,
    move: {
      state: MoveState.MOVED,
      stand: MoveStand.NEEDS_SOMEBODY,
      comparison: { ...same, word: ComparisonWord.WORSE },
    },
  },
  {
    user: "gasthof",
    domain: "gasthof-linde.example",
    gb: 1.1,
    move: { state: MoveState.LOOKED, stand: MoveStand.NEEDS_SOMEBODY, projectId: "" },
    decide: "It wants PHP 5.6, which is not here.",
  },
  {
    user: "foto77",
    domain: "foto-77.example",
    gb: 38,
    move: {
      state: MoveState.FAILED,
      stand: MoveStand.NEEDS_SOMEBODY,
      problem: "The disk of hel-1 was full while its files came.",
    },
  },
  {
    user: "kanzleibr",
    domain: "kanzlei-brandt.example",
    gb: 5.9,
    move: {
      state: MoveState.MOVING,
      stand: MoveStand.COMING,
      at: "files",
      bytesRead: 3_100n * MB,
      bytes: 5_900n * MB,
    },
  },
  {
    user: "tulpenhof",
    domain: "tulpenhof.example",
    gb: 0.8,
    move: { state: MoveState.MOVED, stand: MoveStand.READY, comparison: same },
  },
  {
    user: "ruderverein",
    domain: "ruderverein.example",
    gb: 2.7,
    move: {
      state: MoveState.MOVED,
      stand: MoveStand.READY,
      comparison: { ...same, word: ComparisonWord.DIFFERENT },
    },
  },
  {
    user: "spielplatz",
    domain: "spielplatz.example",
    gb: 0.4,
    move: {
      state: MoveState.LIVE,
      stand: MoveStand.LIVE,
      liveAt: ago(3 * day),
      comparison: same,
      switch: {
        job: SwitchJob.SWITCH,
        state: SwitchState.DONE,
        here: true,
        led: true,
        switchedAt: ago(3 * day),
      },
    },
  },
  { user: "weinladen", domain: "weinladen.example", gb: 3.3 },
];

const rest = Array.from({ length: 204 }, (_, i) => {
  const user = `web${String(i + 1).padStart(3, "0")}`;
  const like = first[i < 110 ? 4 : i < 176 ? 6 : 7];
  return { ...like, user, domain: `${user}.example`, gb: 1 + (i % 9), decide: undefined };
});

const accounts = [...first, ...rest].map((a) => ({
  user: a.user,
  domain: a.domain,
  domains: a.user === "marinaweb" ? ["boats.marina-sailing.example"] : [],
  package: a.gb > 5 ? "business" : "small",
  owner: "root",
  bytes: BigInt(Math.round(a.gb * 1000)) * MB,
  phpVersions: [a.decide ? "5.6" : "8.2"],
  notes: a.decide ? [{ kind: OldAccountNoteKind.DECIDE, text: a.decide }] : [],
  move: a.move && move(a.user, a.domain, a.move),
}));

const now = {
  nightly: true,
  paused: false,
  atOnce: 3,
  megabytesPerSecond: 0,
  accepted: false,
};

const marina = () => {
  const m = accounts.find((a) => a.user === "marinaweb")?.move ?? {};
  return now.accepted
    ? {
        ...m,
        stand: MoveStand.READY,
        comparison: {
          ...same,
          word: ComparisonWord.WORSE,
          acceptedAt: ago(0),
          acceptedBy: "Jonas Falk",
        },
      }
    : m;
};

const server = () => ({
  id: "old",
  nodeId: "hel-1",
  nodeName: "hel-1",
  host,
  port: 22,
  software: "OpenSSH_8.0",
  confirmedAt: ago(9 * day),
  lookedAt: ago(6 * hour),
  panel: "cPanel",
  system: "AlmaLinux 8.10",
  accounts: accounts.length,
  stands: [
    { stand: MoveStand.NEEDS_SOMEBODY, accounts: now.accepted ? 2 : 3 },
    { stand: MoveStand.COMING, accounts: 1 },
    { stand: MoveStand.READY, accounts: now.accepted ? 113 : 112 },
    { stand: MoveStand.LIVE, accounts: 67 },
  ],
  nightly: now.nightly,
  paused: now.paused,
  atOnce: now.atOnce,
  megabytesPerSecond: now.megabytesPerSecond,
});

const page = (path: string, word = ComparisonWord.SAME, differences: PageDifference[] = []) => ({
  path,
  word,
  differences,
  old: { status: 200, words: 420, title: "Marina Sailing" },
  here: { status: 200, words: 418, title: "Marina Sailing" },
});

/** The old server that Jonas empties, and the accounts of it. */
export const moving = (): Made[] => [
  made(OldServerService, {
    listOldServers: () => ({ servers: [server()] }),
    getOldServer: () => ({
      server: server(),
      accounts: accounts.map((a) => (a.user === "marinaweb" ? { ...a, move: marina() } : a)),
      packages: [
        {
          name: "small",
          accounts: 160,
          diskMegabytes: 5120n,
          addonDomains: 2n,
          mailboxes: 10n,
          databases: 5n,
          planId: "small",
        },
        {
          name: "business",
          accounts: 52,
          diskMegabytes: -1n,
          addonDomains: -1n,
          mailboxes: -1n,
          databases: -1n,
          planId: "large",
        },
      ],
      spaces: [{ folder: "/home", freeBytes: 210n * GB }],
      roomBytes: 900n * GB,
      need: {
        accounts: 145,
        led: 67,
        ledAt: ago(4 * minute),
        domains: 74,
        onItsNameServers: 9,
        leadingThere: 4,
        untoldRecords: ["spielplatz"],
      },
    }),
    changeOldServer: (r) => {
      Object.assign(now, {
        nightly: r.nightly,
        paused: r.paused,
        atOnce: r.atOnce,
        megabytesPerSecond: r.megabytesPerSecond,
      });
      return {};
    },
    saveOldServerReport: () => ({ fileName: "report.txt", text: "Accounts: 212\nHere: 180\n" }),
  }),
  made(MoveService, {
    listMoves: () => ({
      folders: [
        {
          nodeId: "hel-1",
          nodeName: "hel-1",
          folder: "/var/lib/innkeeper/moves",
          archives: [
            { name: "cpmove-birke.tar.gz", bytes: 640n * MB, modifiedAt: ago(2 * day), parts: 1 },
          ],
        },
      ],
      moves: [],
    }),
    getMove: ({ id }) => {
      const a = accounts.find((x) => x.user === id) ?? accounts[0];
      const m = a?.user === "marinaweb" ? marina() : a?.move;
      return {
        move: m,
        choices: {
          projectName: a?.user,
          customerId: customers[4]?.id,
          planId: "small",
          timeZone: "Europe/Berlin",
        },
        undecided: m?.state === MoveState.LOOKED,
        lines: [
          { part: MovePart.SITES, word: MoveWord.COMES, name: a?.domain, text: "with WordPress." },
          {
            part: MovePart.SITES,
            word: a?.user === "gasthof" ? MoveWord.DECIDE : MoveWord.COMES,
            name: "PHP",
            text:
              a?.user === "gasthof"
                ? "It runs with 5.6, which is not here. Choose 8.1, and look whether it works."
                : "It runs with 8.2, as before.",
          },
          { part: MovePart.DATABASES, word: MoveWord.COMES, name: "Two databases" },
          { part: MovePart.MAIL, word: MoveWord.COMES, name: "Nine mailboxes" },
          {
            part: MovePart.JOBS,
            word: MoveWord.COMES,
            name: "Four jobs",
            text: "stand still until it is live.",
          },
          {
            part: MovePart.OTHER,
            word: MoveWord.STAYS,
            name: "The statistics of AWStats",
            text: "are of no use here.",
          },
        ],
        report: m?.projectId
          ? {
              files: 11_204n,
              bytes: 3_900n * MB,
              databases: [
                { name: "marinaweb_wp", engine: "mariadb", tables: 42 },
                { name: "marinaweb_shop", engine: "mariadb", tables: 61 },
              ],
              mailboxes: [
                { address: "info@marina-sailing.example", messages: 9_110n },
                { address: "hafen@marina-sailing.example", messages: 5_200n },
              ],
            }
          : undefined,
        comparedSites: m?.comparison
          ? [
              {
                host: "marina-sailing.example",
                word: m.comparison.word,
                pages: [
                  ...["/", "/about", "/courses", "/prices"].map((path) => page(path)),
                  ...(m.comparison.word === ComparisonWord.WORSE
                    ? [
                        {
                          ...page("/boats", ComparisonWord.WORSE, [PageDifference.PARTS]),
                          missing: ["/img/b1.jpg", "/img/b2.jpg"],
                        },
                        page("/contact", ComparisonWord.WORSE, [PageDifference.PHP]),
                      ]
                    : []),
                ],
              },
            ]
          : [],
        comparedMailboxes: m?.comparison
          ? [{ address: "info@marina-sailing.example", messages: 9_110n, oldMessages: 9_110n }]
          : [],
      };
    },
    acceptComparison: () => {
      now.accepted = true;
      return {};
    },
  }),
  made(SwitchService, {
    getSwitch: ({ id }) => {
      const m = accounts.find((x) => x.user === id)?.move;
      return m?.switch
        ? {
            switch: m.switch,
            lookedAt: ago(hour),
            domains: [
              {
                name: m.domain,
                web: DomainPlace.HERE,
                mail: DomainPlace.HERE,
                hasMail: true,
                servers: DomainPlace.ELSE,
              },
            ],
          }
        : {
            obstacles: [],
            records: [],
          };
    },
  }),
];
