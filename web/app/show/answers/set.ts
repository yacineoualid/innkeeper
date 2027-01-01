// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  AiProvider,
  AiService,
  BackupService,
  BackupState,
  BackupTarget,
  BringService,
  CheckResult,
  HostingModel,
  NameServerService,
  Nameservers,
  type NewSiteDomainSchema,
  OldVersions,
  Profile,
  Purpose,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  SetupStep,
  SiteAddressService,
  TeamService,
} from "@innkeeper/api";
import { ago, day, hour, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

/** What Jonas said at the beginning, until he says something else. */
let answers: SetupAnswers = create(SetupAnswersSchema, {
  language: "en",
  purpose: Purpose.COMMERCIAL,
  hostingModel: HostingModel.SHARED,
  identity: {
    panelDomain: "my.nordlicht.example",
    hostname: "fra-1.nordlicht.example",
    publicIpv4: "203.0.113.10",
    publicIpv6: "2001:db8:4::10",
    nameservers: Nameservers.OWN,
    nameserverNames: ["ns1.nordlicht.example", "ns2.nordlicht.example"],
    acmeEmail: "jonas@nordlicht.example",
  },
  email: {
    host: "smtp.nordlicht.example",
    port: 587,
    sender: "panel@nordlicht.example",
    user: "panel@nordlicht.example",
  },
  backups: {
    target: BackupTarget.S3,
    s3: {
      endpoint: "https://s3.lagerhaus.example",
      bucket: "nordlicht-backups",
      region: "fra",
      accessKeyId: "AKNORDLICHT",
    },
    keep: { days: 14, weeks: 8, months: 12 },
  },
  ai: { provider: AiProvider.ANTHROPIC },
  done: [
    SetupStep.PURPOSE,
    SetupStep.HOSTING_MODEL,
    SetupStep.ROLES,
    SetupStep.IDENTITY,
    SetupStep.EMAIL,
    SetupStep.BACKUPS,
    SetupStep.BUSINESS,
    SetupStep.AI,
  ],
});

const now = {
  bring: true,
  copies: [] as { id: string; name: string; addresses: string[] }[],
  newSites: {
    domain: "nordlicht.site",
    leadsHere: true,
    oneCertificate: true,
    sites: 38,
    lookedAt: ago(3 * hour),
  } as MessageInitShape<typeof NewSiteDomainSchema>,
  ownAt: ago(5 * hour),
  kitAt: ago(200 * day),
  model: "large-2",
};

const key = {
  name: "nordlicht-copy",
  algorithm: "hmac-sha256",
  secret: "bm90IGEgcmVhbCBrZXksIGJ1dCBvbmUgZm9yIHNob3c=",
  addresses: ["203.0.113.10"],
};

const roles: [id: string, name: string, description: string][] = [
  ["owner", "Owner", "Full control of the installation, including staff and roles."],
  ["admin", "System administrator", "Runs servers, hosting and settings, and reads the audit log."],
  ["billing", "Billing", "Looks after products, prices, invoices and payments."],
  ["support", "Support", "Answers customers and looks after their services."],
  ["auditor", "Auditor", "Reads the audit log, and changes nothing."],
];

/** What was said once, and holds until somebody changes it. */
export const settled = (): Made[] => [
  made(SetupService, {
    getSetup: () => ({
      setup: {
        profile: Profile.COMMERCIAL_SHARED,
        finishedAt: ago(1100 * day),
        answers,
        secrets: { s3SecretKey: true, smtpPassword: true, aiKey: true },
        emailStatus: { sentAt: ago(4 * minute) },
        watchdogStatus: answers.watchdogUrl ? { calledAt: ago(minute) } : undefined,
        localServer: { name: "fra-1", online: true },
      },
    }),
    saveSetup: (r) => {
      if (r.answers) answers = clone(SetupAnswersSchema, r.answers);
      return {};
    },
    sendTestEmail: () => ({ address: "jonas@nordlicht.example" }),
    checkEmail: () => ({
      checks: [
        { id: "port", result: CheckResult.PASS, message: "Port 25 to other mail servers is open." },
        {
          id: "ptr",
          result: CheckResult.PASS,
          message: "203.0.113.10 is fra-1.nordlicht.example, and that leads back.",
        },
        {
          id: "ptr6",
          result: CheckResult.WARNING,
          message: "2001:db8:4::10 has no name in reverse DNS.",
          fix: "Enter fra-1.nordlicht.example for it where you rent the server.",
        },
      ],
    }),
  }),
  made(NameServerService, {
    getNameServers: () => ({
      names: [
        {
          name: "ns1.nordlicht.example",
          nodeId: "fra-1",
          nodeName: "fra-1",
          addresses: ["203.0.113.10"],
          found: ["203.0.113.10"],
          leadsThere: true,
        },
        {
          name: "ns2.nordlicht.example",
          nodeId: "hel-1",
          nodeName: "hel-1",
          addresses: ["198.51.100.20"],
          found: ["198.51.100.20"],
          leadsThere: true,
        },
      ],
      servers: [
        { nodeId: "fra-1", name: "fra-1", online: true, publicIpv4: "203.0.113.10", inSetup: true },
        { nodeId: "hel-1", name: "hel-1", online: true, publicIpv4: "198.51.100.20" },
      ],
      copies: now.copies,
      zones: 412,
    }),
    addCopy: ({ name, addresses }) => {
      const copy = { id: `c${now.copies.length}`, name, addresses };
      now.copies.push(copy);
      return { copy, key };
    },
    showCopyKey: () => ({ key }),
    removeCopy: ({ id }) => {
      now.copies = now.copies.filter((c) => c.id !== id);
      return {};
    },
  }),
  made(SiteAddressService, {
    getNewSiteDomain: () => ({ domain: now.newSites }),
    setNewSiteDomain: ({ domain }) => {
      now.newSites = {
        domain,
        leadsHere: false,
        found: ["192.0.2.80"],
        records: [
          { name: `*.${domain}`, type: "A", value: "203.0.113.10" },
          { name: `*.${domain}`, type: "AAAA", value: "2001:db8:4::10" },
        ],
        lookedAt: ago(0),
      };
      return {};
    },
  }),
  made(BringService, {
    readBringSettings: () => ({ customers: now.bring }),
    setBringSettings: ({ customers }) => {
      now.bring = customers;
      return {};
    },
  }),
  made(BackupService, {
    getBackupPlace: () => ({
      place: { name: "nordlicht-backups at s3.lagerhaus.example", oldVersions: OldVersions.KEPT },
    }),
    getOwnBackup: () => ({
      place: { name: "nordlicht-backups at s3.lagerhaus.example" },
      backups: [
        { id: "b1", state: BackupState.SUCCEEDED, startedAt: now.ownAt, endedAt: now.ownAt },
      ],
      storedBytes: 184_000_000n,
      nextAt: ago(-19 * hour),
      kitTakenAt: now.kitAt,
      kitTakenBy: "Jonas Falk",
    }),
    startOwnBackup: () => {
      now.ownAt = ago(0);
      return {};
    },
    getRecoveryKit: () => ({ fileName: "recovery-kit.txt", content: "Not a real one." }),
  }),
  made(AiService, {
    getAi: () => ({
      ai: {
        provider: AiProvider.ANTHROPIC,
        ready: true,
        model: now.model,
        uses: {
          atDesk: true,
          firstLook: true,
          ownShare: 5_000_000n,
          allowedBy: "Jonas Falk",
          allowedAt: ago(90 * day),
        },
        settings: { inputPrice: 4_000_000n, outputPrice: 20_000_000n, monthlyBudget: 20_000_000n },
        spent: 3_400_000n,
        spentByItself: 900_000n,
        drafts: { asItWas: 41, changedALittle: 28, changedALot: 9, notUsed: 7 },
      },
    }),
    listModels: () => ({
      models: [
        { id: "large-2", name: "Large 2" },
        { id: "small-2", name: "Small 2" },
      ],
    }),
    setAi: ({ model }) => {
      now.model = model;
      return {};
    },
    tryAi: () => ({ answer: "Hello from here.", milliseconds: 1400, cost: 2_000n }),
  }),
  made(TeamService, {
    listRoles: () => ({
      roles: roles.map(([id, name, description]) => ({ id, name, description })),
    }),
  }),
];
