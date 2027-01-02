// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ContainerAppSchema,
  ContainerAppService,
  ContainerServiceState,
  type EnvironmentVariableSchema,
  ProcessKind,
  type ProcessRunSchema,
  ProcessRunState,
  ProcessSchema,
  ProcessService,
  ProcessState,
  RuntimeKind,
} from "@innkeeper/api";
import { ago, day, hour, MB, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

const second = 1000;

/** What runs in the studio's project besides its websites. */
const studio = "studio-kern";

const node = { kind: RuntimeKind.NODE, version: "22" };
const python = { kind: RuntimeKind.PYTHON, version: "3.12" };
const php = { kind: RuntimeKind.PHP, version: "8.4" };

const tomorrow = (hour: number) => {
  const now = new Date();
  return timestampFromDate(new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, hour));
};

const processes = [
  create(ProcessSchema, {
    id: "p-booking",
    projectId: studio,
    name: "booking",
    kind: ProcessKind.WEB,
    port: 20001,
    state: ProcessState.READY,
    settings: {
      command: "node server.js",
      folder: "apps/booking",
      runtime: node,
      healthPath: "/healthz",
      memoryMaxBytes: 512n * MB,
      buildCommand: "npm ci && npm run build",
    },
    environment: [{ name: "BOOKING_CALENDAR", value: "studio", updatedAt: ago(20 * day) }],
    createdAt: ago(90 * day),
  }),
  create(ProcessSchema, {
    id: "p-prices",
    projectId: studio,
    name: "import-of-prices",
    kind: ProcessKind.WORKER,
    state: ProcessState.FAILED,
    reason: "Restarting",
    message:
      "it ended by itself four times since 08:10, and is not started again.\nTraceback (most recent call last):\nKeyError: 'price_net'",
    settings: { command: "python import.py", folder: "apps/prices", runtime: python },
    createdAt: ago(60 * day),
  }),
  create(ProcessSchema, {
    id: "p-queue",
    projectId: studio,
    name: "queue-of-the-shop",
    kind: ProcessKind.WORKER,
    state: ProcessState.READY,
    settings: { command: "php artisan queue:work", folder: "sites/shop", runtime: php },
    createdAt: ago(60 * day),
  }),
  create(ProcessSchema, {
    id: "p-reports",
    projectId: studio,
    name: "send-the-reports",
    kind: ProcessKind.SCHEDULED,
    state: ProcessState.READY,
    settings: {
      command: "node reports.js",
      folder: "apps/booking",
      runtime: node,
      schedule: "0 6 * * *",
      timeZone: "Europe/Berlin",
      timeLimitSeconds: 3600,
    },
    nextRuns: [tomorrow(6)],
    createdAt: ago(60 * day),
  }),
];

const environment: MessageInitShape<typeof EnvironmentVariableSchema>[] = [
  { name: "NODE_ENV", value: "production", updatedAt: ago(60 * day) },
  { name: "MAIL_FROM", value: "hello@studio-kern.example", updatedAt: ago(60 * day) },
  { name: "DATABASE_URL", secret: true, updatedAt: ago(60 * day) },
  { name: "STRIPE_KEY", secret: true, updatedAt: ago(12 * day) },
];

const apps = [
  create(ContainerAppSchema, {
    id: "c-umami",
    projectId: studio,
    name: "umami",
    state: ProcessState.READY,
    file: "services:\n  umami:\n    image: ghcr.io/umami-software/umami:3\n  db:\n    image: postgres:16\n",
    services: [
      {
        name: "umami",
        image: "ghcr.io/umami-software/umami:3",
        ports: [{ containerPort: 3000, port: 20002 }],
        state: ContainerServiceState.RUNNING,
      },
      {
        name: "db",
        image: "docker.io/library/postgres:16",
        volumes: ["data"],
        state: ContainerServiceState.RUNNING,
      },
    ],
    catalog: { appId: "umami", name: "Umami", revision: 3 },
    createdAt: ago(40 * day),
  }),
];

/** Each morning, a few seconds. One went wrong. */
const runs = Array.from({ length: 20 }, (_, i): MessageInitShape<typeof ProcessRunSchema> => {
  const began = i * day + 4 * hour;
  const took = i === 11 ? 9 * second : (3 + ((i * 7) % 5) / 2) * second;
  return {
    id: `r${i}`,
    state: i === 11 ? ProcessRunState.FAILED : ProcessRunState.SUCCEEDED,
    startedAt: ago(began),
    endedAt: ago(began - took),
    exitStatus: i === 11 ? 1 : 0,
  };
});

const find = (id: string) => processes.find((p) => p.id === id);

export function whatRuns(): Made[] {
  return [
    made(ProcessService, {
      listProcesses: (r) =>
        r.projectId === studio
          ? { processes, environment, runtimes: [{ kind: RuntimeKind.NONE }, node, python, php] }
          : { runtimes: [{ kind: RuntimeKind.NONE }, node, python, php] },
      listProcessRuns: () => ({ runs, readAt: ago(0) }),
      readProcessLog: (r) => ({
        lines: (r.id === "p-prices"
          ? [
              "Reading prices.csv, 1,204 rows",
              "Traceback (most recent call last):",
              "KeyError: 'price_net'",
            ]
          : ["Listening on 127.0.0.1:20001", "GET /healthz 200 in 2 ms"]
        ).map((text, i) => ({ time: ago((9 - i) * minute), text })),
        readAt: ago(0),
      }),
      readProcessBuild: () => ({ readAt: ago(0) }),
      stopProcess: (r) => {
        const p = find(r.id);
        if (p) Object.assign(p, { stopped: true, state: ProcessState.STOPPED });
        return { process: p };
      },
      startProcess: (r) => {
        const p = find(r.id);
        if (p) Object.assign(p, { stopped: false, state: ProcessState.READY });
        return { process: p };
      },
      restartProcess: () => ({}),
      runProcess: () => ({}),
      previewSchedule: () => ({ nextRuns: [ago(-minute)] }),
      createProcess: (r) => {
        const p = create(ProcessSchema, {
          id: `p-${r.name}`,
          projectId: r.projectId,
          name: r.name,
          kind: r.kind,
          state: ProcessState.READY,
          settings: r.settings,
          createdAt: ago(0),
        });
        processes.push(p);
        return { process: p };
      },
    }),
    made(ContainerAppService, {
      listContainerApps: (r) => (r.projectId === studio ? { apps } : {}),
      readContainerLog: () => ({ lines: [], readAt: ago(0) }),
      restartContainerApp: () => ({}),
      readVolumeSizes: () => ({ volumes: [{ name: "data", sizeBytes: 120n * MB }] }),
    }),
  ];
}
