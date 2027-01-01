// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  AdviceGrade,
  type AdviceSchema,
  AdviceService,
  AiService,
  AuditService,
  ChangeKind,
  GuardService,
  JobService,
  JobState,
  type NeverBanned,
  SignInService,
  SparedReason,
  UpdateResult,
  UpdateService,
} from "@innkeeper/api";
import { ago, day, hour, minute, servers } from "../house.ts";
import { type Made, made } from "../transport.ts";

type Advice = MessageInitShape<typeof AdviceSchema>;
const { SOON, BETTER } = AdviceGrade;

const wordPress = (site: string, project: string, details: string[]): Advice => ({
  id: `wordpress-updates:${project}:1`,
  grade: SOON,
  title: `The WordPress of ${site} has updates`,
  why: "Most sites that are broken into fall to a hole for which there was an update.",
  what: "Install them with the button on the site's page. The old state is put back if the site does not work then.",
  link: `/panel/projects/${project}/sites/${site}`,
  projectId: project,
  projectName: project,
  details,
});

const advice: Advice[] = [
  {
    id: "restart:fra-1",
    grade: SOON,
    title: "The server waits for a restart",
    why: "Updates are installed that only take effect then, such as those of the kernel. Until then the old one runs, with its holes.",
    what: "Restart the server at a quiet hour. The sites are away for a minute or two.",
    link: "/console/servers/fra-1",
    serverName: "fra-1",
  },
  {
    id: "quotas-off:hel-1",
    grade: SOON,
    title: "Nothing holds customers to their disk space",
    why: "One project that writes without end fills the disk, and then nothing works for anybody.",
    what: "Turn the disk limits on, on the server's page. The server restarts once for it.",
    link: "/console/servers/hel-1/work",
    serverName: "hel-1",
  },
  wordPress("journal", "radio-quer", [
    "WordPress 6.8.1 → 6.9",
    "WooCommerce 10.1 → 10.4",
    "Contact Form 7 6.0 → 6.1.4",
  ]),
  {
    id: "dmarc:praxis-vogt.example",
    grade: SOON,
    title: "The domain praxis-vogt.example does not say what to do with fakes",
    why: "Without a DMARC record, others can hardly tell who writes in the domain's name. Large providers trust its real mail less, and may refuse it.",
    what: "Add the record that the domain's page under Email shows.",
    link: "/panel/projects/praxis-dr-vogt/email",
    projectId: "praxis-dr-vogt",
    projectName: "praxis-dr-vogt",
  },
  {
    id: "php:1",
    grade: BETTER,
    title: "The site booking runs on PHP 8.2, which ends soon",
    why: "The PHP project closes holes in it until 31 December 2026, and not after that.",
    what: "Choose a newer version in the site's settings, and look whether the site works. It goes back just as fast.",
    link: "/panel/projects/harbour-books/sites/booking/runs",
    projectId: "harbour-books",
    projectName: "harbour-books",
  },
  {
    id: "passkeys-one",
    grade: BETTER,
    title: "Some of the staff have a single passkey",
    why: "Whoever loses the device with it cannot sign in, and somebody else has to let them back in.",
    what: "Have each of them add a second one, such as on a phone, in Your account, under their name.",
    link: "/console/account",
    details: ["Mira Schulz (mira@nordlicht.example)"],
  },
  {
    id: "watchdog-none",
    grade: BETTER,
    title: "Nobody hears when the whole server is down",
    why: "A server that is off cannot write an email.",
    what: "Take a free service that expects a call every few minutes, and enter its address in the settings.",
    link: "/console/settings",
    putAway: {
      by: "Jonas Falk",
      reason: "The provider calls us.",
      at: ago(50 * day),
      until: ago(-315 * day),
    },
  },
];

const inOrder = [
  "Backups go to another place than the projects",
  "Somebody has the recovery kit",
  "Innkeeper can write to you",
  "SSH lets nobody in with a password on all servers",
  "A firewall runs on all servers",
  "Customers are held to their disk space on fra-1 and fra-2",
  "The system closes its holes by itself on all servers",
  "Every project has a nightly backup",
  "No files look wrong in 231 projects",
];

/** What somebody changes here, until the page is loaded anew. */
const now = {
  explained: false,
  never: [{ address: "192.0.2.44", note: "The office" }] as Pick<NeverBanned, "address" | "note">[],
  guards: true,
  daily: true,
};

const jobs: [JobState, string, string, number, string?][] = [
  [JobState.RUNNING, "event", "invoice.issued mailer", 1],
  [JobState.RETRYABLE, "event", "hook.call books", 4, "the other side answered 503"],
  [JobState.SCHEDULED, "cleanup", "", 0],
  [JobState.COMPLETED, "event", "account.created mailer", 1],
  [JobState.COMPLETED, "cleanup", "", 1],
  [JobState.DISCARDED, "event", "ticket.answered mailer", 10, "the relay refused the recipient"],
];

/** What Innkeeper looks at by itself: advice, sign-ins that fail, newer versions, and its jobs. */
export const watched = (): Made[] => [
  made(AdviceService, {
    listAdvice: () => ({ advice, inOrder }),
    putAdviceAway: (r) => {
      const a = advice.find((x) => x.id === r.id);
      if (a) {
        a.putAway = { by: "Jonas Falk", reason: r.reason, at: ago(0), until: ago(-365 * day) };
      }
      return {};
    },
    takeAdviceBack: (r) => {
      const a = advice.find((x) => x.id === r.id);
      if (a) a.putAway = undefined;
      return {};
    },
  }),
  made(AiService, {
    getExplainedAdvice: () => ({ explained: now.explained ? explained() : undefined }),
    explainAdvice: () => {
      now.explained = true;
      return { explained: explained() };
    },
  }),
  made(GuardService, {
    getGuard: () => ({
      settings: { on: now.guards, never: now.never },
      bans: now.guards
        ? ["198.51.100.23", "198.51.100.77", "2001:db8:44:1::/64"].map((address, i) => ({
            id: address,
            address,
            service: i === 2 ? SignInService.MAIL : SignInService.SSH,
            server: ["fra-1", "fra-1", "hel-1"][i] as string,
            failures: 6 + i * 9,
            beganAt: ago((9 + i * 31) * minute),
            endsAt: ago(-50 * minute),
          }))
        : [],
      banned: now.guards ? 14 : 0,
      ended: [
        {
          id: "over",
          address: "203.0.113.99",
          service: SignInService.PANEL,
          failures: 10,
          beganAt: ago(6 * hour),
          endsAt: ago(5 * hour),
          liftedAt: ago(5.5 * hour),
        },
      ],
      lastDay: [
        { service: SignInService.SSH, count: 4_812n },
        { service: SignInService.MAIL, count: 96n },
      ],
      spared: [
        {
          address: "192.0.2.44",
          service: SignInService.MAIL,
          server: "fra-1",
          failures: 41,
          at: ago(2 * hour),
          reason: SparedReason.LISTED,
        },
      ],
    }),
    setGuard: (r) => {
      now.guards = r.settings?.on ?? false;
      now.never = r.settings?.never.map(({ address, note }) => ({ address, note })) ?? [];
      return {};
    },
  }),
  made(UpdateService, {
    getUpdates: () => ({
      updates: {
        version: "0.4.0-alpha.1",
        daily: now.daily,
        lookedAt: ago(3 * hour),
        servers: servers.map((s, i) => ({
          nodeId: s.id,
          name: s.id,
          version: "0.4.0-alpha.1",
          main: i === 0,
        })),
        backsUp: true,
        run: {
          version: "0.4.0-alpha.1",
          startedBy: "Jonas Falk",
          startedAt: ago(30 * day),
          endedAt: ago(30 * day),
          result: UpdateResult.INSTALLED,
        },
        newer: {
          version: "0.4.0-alpha.2",
          date: "2026-12-30",
          url: "https://github.com/yacineoualid/innkeeper/releases",
          mends: [
            "somebody with an account here could read the name of another customer's database",
          ],
          from: "0.3.0",
          changes: [
            { kind: ChangeKind.FIX, text: "A bill with a voucher and a setup fee was a cent off" },
            { kind: ChangeKind.FIX, text: "Mail with a very long subject was refused" },
            { kind: ChangeKind.FEATURE, text: "Domains that end in .ie can be sold" },
            { kind: ChangeKind.FEATURE, text: "Settings can be found by what they do" },
          ],
        },
      },
    }),
    setDailyLook: (r) => {
      now.daily = r.daily;
      return {};
    },
    lookForUpdates: () => ({}),
  }),
  made(JobService, {
    listJobs: (r) => ({
      jobs: jobs
        .map(([state, kind, about, attempt, failed], i) => {
          const [type, subscriber] = about.split(" ");
          return {
            id: BigInt(88_410 - i * 7),
            kind,
            state,
            queue: "default",
            attempt,
            maxAttempts: 10,
            argsJson: type ? JSON.stringify({ subscriber, event: { type } }) : "{}",
            errors: failed ? [{ attempt, at: ago(20 * minute), message: failed }] : [],
            createdAt: ago((i * 11 + 1) * minute),
            attemptedAt: ago(i * 11 * minute),
            scheduledAt: ago(-12 * minute),
            finalizedAt:
              state === JobState.COMPLETED || state === JobState.DISCARDED
                ? ago(i * 11 * minute)
                : undefined,
          };
        })
        .filter((j) => r.states.length === 0 || r.states.includes(j.state)),
    }),
  }),
  made(AuditService, { verifyLog: () => ({ intact: true, eventsChecked: 9_100n }) }),
];

const explained = () => ({
  summary:
    "Begin with the disk limits of hel-1. They take a restart, and fra-1 waits for one, too: one quiet hour is enough for both.",
  model: "claude-opus",
  at: ago(0),
  entries: [
    { adviceId: "quotas-off:hel-1", why: "A full disk there would stop 50 sites at once." },
    { adviceId: "restart:fra-1", why: "In the same hour." },
  ],
});
