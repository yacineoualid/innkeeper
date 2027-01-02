// SPDX-License-Identifier: AGPL-3.0-only

import {
  FileCheckService,
  FirewallService,
  FirewallState,
  FtpService,
  MailListState,
  MailServerService,
  MailState,
  type NodeRole,
  NodeService,
  NodeStatus,
  Protocol,
  QuotaService,
  QuotaState,
  RulePurpose,
} from "@innkeeper/api";
import { ago, day, hour, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

const { TCP, UDP } = Protocol;
const { SITES, PANEL, MAIL, DNS, SSH, SERVERS } = RulePurpose;

/** What somebody changes here, until the page is loaded anew. */
const now = {
  spam: true,
  scanner: true,
  ftp: false,
  tokens: [] as { id: string; roles: NodeRole[]; at: number }[],
  arrived: false,
};
// The clock of the show house stands still, and a timer goes on.
let arrives: ReturnType<typeof setTimeout>;

/** The one that answers the command that Jonas has just copied, some seconds later. */
export const newcomer = () =>
  now.arrived
    ? [
        {
          id: "fra-3",
          name: "fra-3",
          roles: now.tokens.at(-1)?.roles ?? [],
          status: NodeStatus.ONLINE,
          enrolledAt: ago(0),
          lastSeenAt: ago(0),
          agentVersion: "v0.4.0-alpha.1",
          address: "203.0.113.12",
          facts: { osId: "ubuntu", osVersion: "24.04", osName: "Ubuntu 24.04.4 LTS", cpus: 16 },
        },
      ]
    : [];

/** What was set up once on each server, and who gets in. */
export const machines = (): Made[] => [
  made(NodeService, {
    listJoinTokens: () => ({
      joinTokens: now.arrived
        ? []
        : now.tokens.map((t) => ({
            id: t.id,
            roles: t.roles,
            createdAt: ago(Date.now() - t.at),
            expiresAt: ago(Date.now() - t.at - hour),
            createdByName: "Jonas Falk",
          })),
    }),
    createJoinToken: (r) => {
      const token = { id: `t${now.tokens.length}`, roles: [...r.roles], at: Date.now() };
      now.tokens.push(token);
      clearTimeout(arrives);
      arrives = setTimeout(() => {
        now.arrived = true;
      }, 6_000);
      return {
        joinToken: { id: token.id, roles: token.roles },
        token: "ikjoin_eyJhIjoiMjAzLjAuMTEzLjEwOjg0NDQiLCJzIjoiN1E0SyJ9",
      };
    },
    cancelJoinToken: (r) => {
      now.tokens = now.tokens.filter((t) => t.id !== r.id);
      clearTimeout(arrives);
      return {};
    },
  }),
  made(QuotaService, {
    getQuotas: (r) => ({
      state: r.nodeId === "hel-1" ? QuotaState.OFF : QuotaState.ON,
      fileSystem: "ext4",
      mount: "/",
      boot: "one",
    }),
  }),
  made(FileCheckService, {
    getVirusScanner: () => ({
      on: now.scanner,
      possible: true,
      signaturesAt: now.scanner ? ago(5 * hour) : undefined,
    }),
    setVirusScanner: (r) => {
      now.scanner = r.on;
      return {};
    },
  }),
  made(FtpService, {
    getFtpServer: () => ({ on: now.ftp, accounts: 3, host: "fra-1.nordlicht.example" }),
    setFtpServer: (r) => {
      now.ftp = r.on;
      return {};
    },
  }),
  made(MailServerService, {
    getMailServer: (r) =>
      r.nodeId === "hel-1"
        ? { host: "hel-1.nordlicht.example", state: MailState.UNSPECIFIED, looksForSpam: true }
        : {
            host: `${r.nodeId}.nordlicht.example`,
            state: MailState.READY,
            looksForSpam: now.spam,
            learnedSpam: 1_204n,
            learnedGood: 388n,
            learnedEnough: 200,
            lists: ["Spamhaus ZEN", "SpamCop", "PSBL"].map((name, i) => ({
              name,
              address: "203.0.113.10",
              state: i === 2 ? MailListState.SILENT : MailListState.CLEAN,
              link: "https://check.example/",
            })),
          },
    setSpamFilter: (r) => {
      now.spam = r.on;
      return {};
    },
    listMailQueue: (r) =>
      r.nodeId === "fra-1"
        ? {
            count: 2,
            messages: [
              {
                id: "4bQx1",
                from: "hello@annas-tulips.example",
                to: ["order@wholesale.example"],
                at: ago(40 * minute),
                sizeBytes: 48_200n,
                why: "The other server asks to try again later",
              },
              {
                id: "4bQx2",
                from: "desk@praxis-vogt.example",
                to: ["m.keller@far.example"],
                at: ago(3 * hour),
                sizeBytes: 9_100n,
                why: "Nobody answers at far.example",
              },
            ],
          }
        : { count: 0, messages: [] },
  }),
  made(FirewallService, {
    getFirewall: (r) => ({
      state: FirewallState.ON,
      settings: {
        on: true,
        ports:
          r.nodeId === "fra-1"
            ? [{ port: 5432, protocol: TCP, from: ["198.51.100.7"], note: "Reports of the office" }]
            : [],
      },
      rules: [
        { port: 80, protocol: TCP, purpose: SITES },
        { port: 443, protocol: TCP, purpose: SITES },
        { port: 443, protocol: UDP, purpose: SITES },
        ...(r.nodeId === "fra-1" ? [{ port: 8443, protocol: TCP, purpose: PANEL }] : []),
        ...[25, 465, 587, 993, 995].map((port) => ({ port, protocol: TCP, purpose: MAIL })),
        ...(r.nodeId === "fra-1"
          ? [
              { port: 53, protocol: TCP, purpose: DNS },
              { port: 53, protocol: UDP, purpose: DNS },
            ]
          : []),
        { port: 22, protocol: TCP, purpose: SSH },
        ...(r.nodeId === "fra-1" ? [{ port: 8444, protocol: TCP, purpose: SERVERS }] : []),
      ],
      customers: true,
      inside: r.nodeId === "fra-1" ? [{ address: "10.0.0.5", note: "Their shared cache" }] : [],
    }),
    listListeners: () => ({ listeners: [] }),
  }),
];

/** The certificates of a server's edge that run out first. */
export const certificates = [
  ["annas-tulips.example", 31],
  ["www.annas-tulips.example", 31],
  ["cafe-lumen.example", 38],
  ["harbour-books.example", 44],
  ["praxis-vogt.example", 61],
].map(([host, days]) => ({
  host: host as string,
  issuer: "R11",
  notAfter: ago(-(days as number) * day),
}));
