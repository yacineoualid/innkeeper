// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { durationFromMs } from "@bufbuild/protobuf/wkt";
import {
  AccountService,
  AdviceGrade,
  AdviceService,
  AiProvider,
  AiService,
  AuditService,
  BackupService,
  BrandService,
  CustomerService,
  EdgeState,
  FraudService,
  GuardService,
  InTheWayKind,
  LeavingService,
  MonitorService,
  NodeRole,
  NodeService,
  NodeStatus,
  NoticeKind,
  NoticeService,
  ServerService,
  SignInService,
  SystemService,
  TeamService,
  UpdateService,
} from "@innkeeper/api";
import { ago, busy, customers, day, GB, hour, MB, minute, servers, slug, wave } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { certificates, newcomer } from "./machines.ts";

/** What a server needs for websites with all that belongs to them. */
const sites = [
  NodeRole.EDGE,
  NodeRole.WEB,
  NodeRole.DATABASE,
  NodeRole.MAIL_MX,
  NodeRole.MAIL_STORE,
  NodeRole.MAIL_OUT,
];

const services = [
  ServerService.EDGE,
  ServerService.WEB_SERVER,
  ServerService.MARIADB,
  ServerService.POSTGRESQL,
  ServerService.NAME_SERVER,
  ServerService.MAIL_SERVER,
  ServerService.MAILBOXES,
  ServerService.SPAM_FILTER,
  ServerService.ATTACK_FILTER,
];

const advice = [
  {
    id: "disk:fra-2",
    grade: AdviceGrade.SOON,
    title: "The disk of fra-2 fills up",
    why: "It is 88% full. When it is full, sites cannot save anything, and mail is refused.",
    what: "Move a large project to hel-1, or give the server a larger disk.",
    link: "/console/servers/fra-2",
    serverName: "fra-2",
  },
  {
    id: "restart:fra-1",
    grade: AdviceGrade.BETTER,
    title: "fra-1 waits for a restart",
    why: "An update of the system holds only after it.",
    what: "Restart it at night: its sites are away for about a minute.",
    link: "/console/servers/fra-1",
    serverName: "fra-1",
  },
];

const deeds: [number, string, string, string][] = [
  [12, "sales.order_accepted", "order", "B-2026-310"],
  [47, "hosting.account_created", "project", "atelier-nova"],
  [95, "support.ticket_answered", "ticket", "2038"],
  [260, "node.updated", "server", "hel-1"],
  [1500, "customer.created", "customer", "Bikes of Westend"],
];

/** What the staff keep in mind of some customers. */
const notes: Record<string, { text?: string; name?: string; at?: Timestamp }> = {
  "cafe-lumen": {
    text: "Luca is on the phone in the morning, and reads mail after 14:00.",
    name: "Mara Feld",
    at: ago(90 * day),
  },
};

export function rest(): Made[] {
  return [
    made(SystemService, {
      getVersion: () => ({
        version: "v0.4.0-alpha.1",
        commit: "5hw0h0u5e",
        buildTime: ago(2 * day),
        goVersion: "go1.27.5",
        platform: "linux/amd64",
      }),
    }),
    made(CustomerService, {
      listCustomers: () => ({
        customers: customers.map((c) => ({
          id: c.id,
          name: c.name,
          createdAt: ago(c.days * day),
          projects: c.project ? 1 : 0,
          people: c.id === "annas-tulips" ? 2 : 1,
          owners: c.owner ? [c.owner] : [],
        })),
      }),
      readCustomerNote: (r) => ({ note: notes[r.customerId] ?? {} }),
      saveCustomerNote: (r) => {
        notes[r.customerId] = r.text ? { text: r.text, name: "Jonas Falk", at: ago(0) } : {};
        return { note: notes[r.customerId] };
      },
      createCustomer: (r) => {
        const next = {
          id: slug(r.name),
          name: r.name,
          owner: "",
          email: r.ownerEmail,
          plan: "small",
          project: "",
          server: "hel-1",
          days: 0,
          usedMb: 0,
        };
        customers.push(next);
        return {
          customer: { id: next.id, name: next.name, createdAt: ago(0) },
          invitation: { id: "inv1", email: r.ownerEmail, role: "owner", createdAt: ago(0) },
          url: "https://my.nordlicht.example/invite#made-up",
        };
      },
    }),
    made(NodeService, {
      listNodes: () => ({
        nodes: servers
          .map((s, i) => ({
            id: s.id,
            name: s.id,
            roles: i === 0 ? [NodeRole.CONTROL, ...sites, NodeRole.DNS] : sites,
            status: NodeStatus.ONLINE,
            enrolledAt: ago((900 - i * 300) * day),
            lastSeenAt: ago(4000),
            agentVersion: "v0.4.0-alpha.1",
            address: s.address,
            certificateExpiresAt: ago(-60 * day),
            facts: {
              hostname: `${s.id}.nordlicht.example`,
              osId: "ubuntu",
              osVersion: "24.04",
              osName: "Ubuntu 24.04.4 LTS",
              kernel: "6.8.0-90-generic",
              arch: "amd64",
              cpus: s.cpus,
              memoryBytes: BigInt(s.memory) * GB,
              cgroupV2: true,
              supported: true,
              sshPort: 22,
              addresses: [s.address],
              systemUpdates: { lookedAt: ago(5 * hour), byThemselves: true, restartWaits: i === 0 },
            },
            edge: {
              state: EdgeState.READY,
              reportedAt: ago(minute),
              hosts: 90 - i * 20,
              issuing: true,
              certificatesTotal: 90 - i * 20,
              certificates,
            },
          }))
          .concat(newcomer() as never),
      }),
    }),
    made(MonitorService, {
      listServerLoads: () => ({
        servers: servers.map((s) => {
          const [cpu, memory, disk] = busy[s.id] ?? [20, 40, 40];
          const total = BigInt(s.memory) * GB;
          const size = BigInt(s.disk) * GB;
          return {
            nodeId: s.id,
            projects: { "fra-1": 96, "fra-2": 88, "hel-1": 47 }[s.id] ?? 0,
            sites: { "fra-1": 90, "fra-2": 70, "hel-1": 50 }[s.id] ?? 0,
            cpu: cpu / 100,
            state: {
              at: ago(minute),
              memoryUsed: (total * BigInt(memory)) / 100n,
              memoryTotal: total,
              disks: [{ path: "/", sizeBytes: size, usedBytes: (size * BigInt(disk)) / 100n }],
            },
          };
        }),
      }),
      getServerMetrics: (r) => {
        const s = servers.find((x) => x.id === r.nodeId) ?? servers[0];
        const [cpu, memory, disk] = busy[r.nodeId] ?? [20, 40, 40];
        const total = BigInt(s?.memory ?? 32) * GB;
        const size = BigInt(s?.disk ?? 900) * GB;
        const used = (size * BigInt(disk)) / 100n;
        return {
          window: { from: ago(hour), until: ago(0), step: durationFromMs(minute) },
          points: Array.from({ length: 60 }, (_, i) => ({
            at: ago((60 - i) * minute),
            cpu: wave(i, cpu / 100, 0.08),
            cpuWaiting: 0.01,
            load: wave(i, (cpu / 100) * 16, 1),
            memoryUsed: (total * BigInt(Math.round(wave(i, memory * 10, 20)))) / 1000n,
            diskRead: 2n * MB,
            diskWritten: 5n * MB,
            networkReceived: 3n * MB,
            networkSent: 9n * MB,
            disks: [{ path: "/", used: disk / 100 }],
            requests: wave(i, 310, 90),
            failedRequests: 0.4,
          })),
          latest: {
            at: ago(minute),
            memoryUsed: (total * BigInt(memory)) / 100n,
            memoryTotal: total,
            swapTotal: 4n * GB,
            disks: [
              {
                path: "/",
                sizeBytes: size,
                usedBytes: used,
                files: 90_000_000n,
                filesUsed: 8_100_000n,
              },
            ],
            services: services.map((service) => ({ service, running: true })),
          },
        };
      },
    }),
    made(AdviceService, { listAdvice: () => ({ advice }) }),
    made(BackupService, {
      getOwnBackup: () => ({
        place: { name: "backups of Nordlicht at a storage of its own" },
        backups: [],
        kitTakenAt: ago(200 * day),
        kitTakenBy: "Jonas Falk",
      }),
      listBackupProblems: () => ({ hasPlace: true, projects: 231 }),
    }),
    made(GuardService, {
      getGuard: () => ({
        settings: { on: true },
        bans: ["198.51.100.23", "198.51.100.77"].map((address, i) => ({
          id: address,
          address,
          service: SignInService.SSH,
          server: "fra-1",
          failures: 6 + i,
          beganAt: ago((9 + i * 31) * minute),
          endsAt: ago(-50 * minute),
        })),
        banned: 14,
      }),
    }),
    made(UpdateService, {
      getUpdates: () => ({
        updates: {
          version: "v0.4.0-alpha.1",
          daily: true,
          lookedAt: ago(3 * hour),
          servers: servers.map((s, i) => ({
            nodeId: s.id,
            name: s.id,
            version: "v0.4.0-alpha.1",
            main: i === 0,
          })),
          backsUp: true,
        },
      }),
    }),
    made(AiService, {
      getAi: () => ({
        ai: {
          provider: AiProvider.ANTHROPIC,
          ready: true,
          uses: { atDesk: true, firstLook: true },
          settings: { monthlyBudget: 20_000_000n },
          spent: 3_400_000n,
        },
      }),
    }),
    made(FraudService, { listFraudWarnings: () => ({ warnings: [] }) }),
    made(TeamService, {
      listInvitations: () => ({ invitations: [] }),
      listMembers: () => ({
        members: [
          {
            user: { id: "jonas", email: "jonas@nordlicht.example", name: "Jonas Falk" },
            role: "owner",
            joinedAt: ago(1300 * day),
            lastActiveAt: ago(0),
          },
          {
            user: { id: "mira", email: "mira@nordlicht.example", name: "Mira Schulz" },
            role: "support",
            joinedAt: ago(300 * day),
            lastActiveAt: ago(2 * hour),
          },
        ],
      }),
    }),
    made(AccountService, {
      listPasskeys: () => ({
        passkeys: [
          { id: "k1", name: "Laptop", createdAt: ago(500 * day), lastUsedAt: ago(hour) },
          { id: "k2", name: "Phone", createdAt: ago(480 * day), lastUsedAt: ago(4 * day) },
        ],
      }),
      listSessions: () => ({
        sessions: [
          {
            id: "s1",
            createdAt: ago(3 * hour),
            lastSeenAt: ago(0),
            expiresAt: ago(-20 * day),
            userAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/151.0",
            ipAddress: "192.0.2.44",
            current: true,
          },
          {
            id: "s2",
            createdAt: ago(9 * day),
            lastSeenAt: ago(4 * day),
            expiresAt: ago(-10 * day),
            userAgent:
              "Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1",
            ipAddress: "198.51.100.7",
          },
        ],
      }),
    }),
    made(NoticeService, {
      listNoticeChoices: () => ({
        emails: true,
        places: [
          {
            customerId: "annas-tulips",
            customerName: "Annas Tulips",
            choices: [
              NoticeKind.SITES,
              NoticeKind.SPACE,
              NoticeKind.LIMITS,
              NoticeKind.MAIL,
              NoticeKind.BACKUPS,
            ].map((kind) => ({ kind, wanted: true })),
          },
        ],
      }),
      setNoticeChoice: () => ({}),
    }),
    made(LeavingService, {
      readLeaving: () => ({
        inTheWay: [
          {
            kind: InTheWayKind.PRODUCTS,
            customerId: "annas-tulips",
            customerName: "Annas Tulips",
            names: ["Medium"],
          },
        ],
      }),
    }),
    made(BrandService, {
      listBrands: () => ({
        brands: [
          {
            id: "nordlicht",
            first: true,
            name: "Nordlicht Hosting",
            host: "my.nordlicht.example",
            url: "https://my.nordlicht.example",
            customers: customers.length,
            leadsHere: true,
            shopOpen: true,
          },
        ],
      }),
    }),
    made(AuditService, {
      listEvents: () => ({
        events: deeds.map(([minutes, action, targetType, targetId], i) => ({
          id: BigInt(9100 - i),
          occurredAt: ago(minutes * minute),
          actorUserId: "jonas",
          actorName: "Jonas Falk",
          actorEmail: "jonas@nordlicht.example",
          actorIp: "192.0.2.44",
          action,
          targetType,
          targetId,
        })),
      }),
    }),
  ];
}
