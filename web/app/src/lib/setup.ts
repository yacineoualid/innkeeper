// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import {
  AISettingsSchema,
  AiProvider,
  BackupRetentionSchema,
  BackupsSchema,
  BackupTarget,
  BusinessSchema,
  CheckResult,
  EmailRelaySchema,
  HostingModel,
  Nameservers,
  NodeRole,
  Profile,
  Purpose,
  RemoteTargetSchema,
  S3TargetSchema,
  type SecretsSet,
  ServerIdentitySchema,
  type Setup,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  SetupStep,
  TaxRegime,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { defaultRetention, describeRetention } from "./backups.ts";
import { nodeRoles, roleName } from "./nodes.ts";

/** Features that a setup profile turns on (ADR-0014). */
export const Feature = {
  Commerce: "commerce",
  Support: "support",
  Customers: "customers",
  MultiServer: "multi_server",
  Resellers: "resellers",
} as const;

/** The installation's profile and features, for every signed-in user. */
export function useInstallation() {
  return useQuery(SetupService.method.getInstallation);
}

const steps: { step: SetupStep; title: string }[] = [
  { step: SetupStep.PURPOSE, title: "Purpose" },
  { step: SetupStep.HOSTING_MODEL, title: "Hosting model" },
  { step: SetupStep.ROLES, title: "Roles of this server" },
  { step: SetupStep.IDENTITY, title: "Server identity" },
  { step: SetupStep.EMAIL, title: "Email" },
  { step: SetupStep.BACKUPS, title: "Backups" },
  { step: SetupStep.BUSINESS, title: "Business" },
  { step: SetupStep.AI, title: "AI" },
];

/** The wizard's last page, after the steps. */
export const REVIEW = "review";
export type WizardPage = SetupStep | typeof REVIEW;

/** The title of a step. */
export function stepTitle(step: WizardPage): string {
  if (step === REVIEW) return "Review and finish";
  return steps.find((s) => s.step === step)?.title ?? "Setup";
}

/** The steps the answers ask, in order: Business only for a commercial service. */
export function wizardSteps(a: SetupAnswers): SetupStep[] {
  return steps
    .map((s) => s.step)
    .filter((s) => s !== SetupStep.BUSINESS || a.purpose === Purpose.COMMERCIAL);
}

/** Whether a step is done: it was saved, and nothing that setup needs is missing in it. */
export function stepComplete(setup: Pick<Setup, "answers" | "issues">, step: WizardPage): boolean {
  if (step === REVIEW) return false;
  return (
    (setup.answers?.done.includes(step) ?? false) && !setup.issues.some((i) => i.step === step)
  );
}

/** What the panel's address is: none, a name of the free service, or a domain of one's own. */
export function panelAddress(host: string): "none" | "free" | "own" {
  if (!host || host === "localhost" || /^[\d.]+$|:/.test(host)) return "none";
  return host.endsWith(".sslip.io") ? "free" : "own";
}

/** Where the wizard resumes: the first step not done, or the review. */
export function firstOpenPage(a: SetupAnswers): WizardPage {
  return wizardSteps(a).find((s) => !a.done.includes(s)) ?? REVIEW;
}

/** The page after page, or the review after the last step. */
export function nextPage(a: SetupAnswers, page: WizardPage): WizardPage {
  if (page === REVIEW) return REVIEW;
  const list = wizardSteps(a);
  return list[list.indexOf(page) + 1] ?? REVIEW;
}

/** The page before page, if any. */
export function previousPage(a: SetupAnswers, page: WizardPage): WizardPage | undefined {
  const list = wizardSteps(a);
  if (page === REVIEW) return list.at(-1);
  const i = list.indexOf(page);
  return i > 0 ? list[i - 1] : undefined;
}

/** The profile that a purpose and a hosting model give. */
export function profileOf(purpose: Purpose, model: HostingModel): Profile {
  if (purpose === Purpose.UNSPECIFIED || model === HostingModel.UNSPECIFIED) {
    return Profile.UNSPECIFIED;
  }
  if (purpose === Purpose.OWN) {
    return model === HostingModel.SINGLE ? Profile.PERSONAL_SERVER : Profile.PERSONAL_SHARED;
  }
  return model === HostingModel.SINGLE ? Profile.COMMERCIAL_SINGLE : Profile.COMMERCIAL_SHARED;
}

const profileNames: Record<Profile, string> = {
  [Profile.UNSPECIFIED]: "Not chosen yet",
  [Profile.PERSONAL_SERVER]: "Personal server",
  [Profile.PERSONAL_SHARED]: "Personal shared",
  [Profile.COMMERCIAL_SINGLE]: "Commercial single server",
  [Profile.COMMERCIAL_SHARED]: "Commercial shared",
};

/** The name of a profile. */
export function profileName(p: Profile): string {
  return profileNames[p] ?? profileNames[Profile.UNSPECIFIED];
}

const featureNames: Record<string, string> = {
  [Feature.Commerce]: "Storefront, checkout and invoices",
  [Feature.Support]: "Support desk",
  [Feature.Customers]: "Customer logins",
  [Feature.MultiServer]: "More than one server",
  [Feature.Resellers]: "Resellers and white-label",
};

/** What a feature is, for people. */
export function featureName(f: string): string {
  return featureNames[f] ?? f;
}

/** The relay's port when none is given. */
export const relayPort = 587;

/** A choice of a radio group: its value, label and a line of help. */
export interface Choice<T> {
  value: T;
  label: string;
  hint?: string;
}

export const purposes: Choice<Purpose>[] = [
  {
    value: Purpose.OWN,
    label: "My own apps and sites",
    hint: "Projects for you and your team. No billing.",
  },
  {
    value: Purpose.COMMERCIAL,
    label: "A commercial hosting service",
    hint: "Customers, plans, invoices and support.",
  },
];

export const models: Choice<HostingModel>[] = [
  {
    value: HostingModel.SINGLE,
    label: "Manage only this server",
    hint: "A panel for one server or VPS.",
  },
  {
    value: HostingModel.SHARED,
    label: "Shared hosting",
    hint: "Many isolated accounts; can grow to many servers.",
  },
];

export const nameserverChoices: Choice<Nameservers>[] = [
  {
    value: Nameservers.EXTERNAL,
    label: "An external DNS provider",
    hint: "The panel shows the records to add there.",
  },
  {
    value: Nameservers.OWN,
    label: "This installation",
    hint: "Its own name servers, such as ns1 and ns2. You change the domains' records in the panel.",
  },
];

export const backupTargets: Choice<BackupTarget>[] = [
  { value: BackupTarget.LOCAL, label: "A directory on this server" },
  { value: BackupTarget.S3, label: "An S3-compatible bucket" },
  {
    value: BackupTarget.REMOTE,
    label: "Another server, over SSH",
    hint: "Comes in a later version: nothing is backed up until then.",
  },
  {
    value: BackupTarget.NONE,
    label: "No backups for now",
    hint: "Not recommended: a lost disk loses every site.",
  },
];

export const taxRegimes: Choice<TaxRegime>[] = [
  { value: TaxRegime.NONE, label: "No tax on invoices" },
  { value: TaxRegime.EU_VAT, label: "EU VAT, with the One-Stop Shop" },
  { value: TaxRegime.OTHER, label: "Another regime, set up later" },
];

export const aiProviders: Choice<AiProvider>[] = [
  { value: AiProvider.NONE, label: "None" },
  { value: AiProvider.ANTHROPIC, label: "Anthropic" },
  { value: AiProvider.OPENAI, label: "OpenAI" },
  { value: AiProvider.GOOGLE, label: "Google" },
  { value: AiProvider.MISTRAL, label: "Mistral" },
  { value: AiProvider.OPENAI_COMPATIBLE, label: "OpenAI-compatible endpoint (such as Ollama)" },
];

/** Whether a provider needs an API key; a compatible endpoint may not. */
export function needsKey(p: AiProvider): boolean {
  return (
    p !== AiProvider.UNSPECIFIED && p !== AiProvider.NONE && p !== AiProvider.OPENAI_COMPATIBLE
  );
}

function labelOf<T>(choices: Choice<T>[], value: T): string {
  return choices.find((c) => c.value === value)?.label ?? "Not answered";
}

/**
 * A copy of the answers with every section present and the empty answers
 * filled from what the control plane detected, for a step not done yet.
 */
export function withDefaults(answers: SetupAnswers, setup: Setup): SetupAnswers {
  const a = clone(SetupAnswersSchema, answers);
  a.identity ??= create(ServerIdentitySchema);
  a.email ??= create(EmailRelaySchema);
  a.backups ??= create(BackupsSchema);
  a.backups.s3 ??= create(S3TargetSchema);
  a.backups.remote ??= create(RemoteTargetSchema);
  a.backups.keep ??= create(BackupRetentionSchema, defaultRetention);
  a.business ??= create(BusinessSchema);
  a.ai ??= create(AISettingsSchema);

  if (a.roles.length === 0) {
    a.roles = setup.localServer?.roles.length
      ? [...setup.localServer.roles]
      : nodeRoles.map((r) => r.role);
  }
  const detected = setup.detected;
  if (!a.done.includes(SetupStep.IDENTITY)) {
    const id = a.identity;
    // Hosted DNS comes later, so most have it elsewhere.
    id.nameservers ||= Nameservers.EXTERNAL;
    if (detected) {
      id.hostname ||= detected.hostname.includes(".") ? detected.hostname : "";
      const publicIPs = detected.addresses.filter((d) => d.public).map((d) => d.ip);
      id.publicIpv4 ||= publicIPs.find((ip) => !ip.includes(":")) ?? "";
      id.publicIpv6 ||= publicIPs.find((ip) => ip.includes(":")) ?? "";
    }
  }
  if (!a.done.includes(SetupStep.AI)) a.ai.provider ||= AiProvider.NONE;
  if (!a.done.includes(SetupStep.BUSINESS)) {
    a.business.invoicePrefix ||= "INV-";
    a.business.invoiceNextNumber ||= 1n;
  }
  return a;
}

/** Suggested nameservers for a host name, such as ns1 and ns2 of its domain. */
export function suggestNameservers(hostname: string): string[] {
  const labels = hostname.split(".");
  if (labels.length < 3) return [];
  const domain = labels.slice(1).join(".");
  return [`ns1.${domain}`, `ns2.${domain}`];
}

/** Rows that sum up a step's answers, for the review and Settings. */
export function summarise(
  step: SetupStep,
  a: SetupAnswers,
  secrets: SecretsSet | undefined,
): [string, string][] {
  const id = a.identity;
  const b = a.backups;
  const biz = a.business;
  switch (step) {
    case SetupStep.PURPOSE:
      return [["Purpose", labelOf(purposes, a.purpose)]];
    case SetupStep.HOSTING_MODEL:
      return [
        ["Hosting model", labelOf(models, a.hostingModel)],
        ["Profile", profileName(profileOf(a.purpose, a.hostingModel))],
      ];
    case SetupStep.ROLES:
      return [
        [
          "Roles",
          a.roles.length
            ? a.roles.map(roleName).join(", ")
            : "As the server joined (all roles, from the installer)",
        ],
      ];
    case SetupStep.IDENTITY:
      return [
        ["Panel", id?.panelDomain || "No address: reached through an SSH tunnel"],
        ["Host name", id?.hostname || "None"],
        [
          "Public addresses",
          [id?.publicIpv4, id?.publicIpv6].filter(Boolean).join(", ") || "Not answered",
        ],
        [
          "DNS",
          id?.nameservers === Nameservers.OWN
            ? `This installation: ${id.nameserverNames.join(", ") || "no nameservers yet"}`
            : labelOf(nameserverChoices, id?.nameservers ?? Nameservers.UNSPECIFIED),
        ],
        ["Contact email for certificates", id?.acmeEmail || "None"],
      ];
    case SetupStep.EMAIL: {
      const e = a.email;
      const rows: [string, string][] = [];
      if (e?.host) {
        rows.push(
          ["Relay", `${e.host}, port ${e.port || relayPort}`],
          ["Emails are from", e.sender || "Not answered"],
        );
        if (e.user) {
          rows.push(
            ["User name", e.user],
            ["Password", secrets?.smtpPassword ? "Stored" : "Not set"],
          );
        }
        rows.push([
          "The projects' mail",
          e.projects ? "Goes through it, too" : "Straight to others",
        ]);
        if (e.projects && e.spf) rows.push(["What SPF needs", e.spf]);
      } else {
        rows.push(["Relay", "None: nobody is written to when something is wrong"]);
      }
      rows.push(["Watchdog", a.watchdogUrl || "None: nobody hears of it when this server is off"]);
      return rows;
    }
    case SetupStep.BACKUPS: {
      const target = b?.target ?? BackupTarget.UNSPECIFIED;
      const rows: [string, string][] = [["Backups", labelOf(backupTargets, target)]];
      if (target === BackupTarget.LOCAL) rows.push(["Directory", b?.localPath || "Not answered"]);
      if (target === BackupTarget.S3) {
        rows.push(["Bucket", [b?.s3?.endpoint, b?.s3?.bucket].filter(Boolean).join(" / ")]);
        rows.push(["Secret key", secrets?.s3SecretKey ? "Stored" : "Not set"]);
      }
      if (target === BackupTarget.REMOTE) {
        const r = b?.remote;
        rows.push(["Server", r?.host ? `${r.user}@${r.host}:${r.port || 22} ${r.path}` : ""]);
      }
      if (target === BackupTarget.LOCAL || target === BackupTarget.S3) {
        rows.push(["Kept", describeRetention(b?.keep)]);
      }
      return rows;
    }
    case SetupStep.BUSINESS:
      return [
        ["Legal name", biz?.legalName || "Not answered"],
        ["Country and currency", [biz?.country, biz?.currency].filter(Boolean).join(", ")],
        ["Tax", labelOf(taxRegimes, biz?.taxRegime ?? TaxRegime.UNSPECIFIED)],
        ["Next invoice", `${biz?.invoicePrefix ?? ""}${(biz?.invoiceNextNumber ?? 0n) || 1}`],
      ];
    case SetupStep.AI: {
      const p = a.ai?.provider ?? AiProvider.UNSPECIFIED;
      const rows: [string, string][] = [["AI provider", labelOf(aiProviders, p)]];
      if (p !== AiProvider.NONE && p !== AiProvider.UNSPECIFIED) {
        rows.push(["API key", secrets?.aiKey ? "Stored" : "Not set"]);
      }
      return rows;
    }
    default:
      return [];
  }
}

const checkTones: Record<CheckResult, { label: string; tone: Tone }> = {
  [CheckResult.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [CheckResult.PASS]: { label: "Pass", tone: "success" },
  [CheckResult.WARNING]: { label: "Warning", tone: "warning" },
  [CheckResult.FAILURE]: { label: "Problem", tone: "danger" },
};

/** A label and tone for a check's result. */
export function describeCheck(result: CheckResult): { label: string; tone: Tone } {
  return checkTones[result] ?? checkTones[CheckResult.UNSPECIFIED];
}

/** Whether role is the control role, which this server always keeps. */
export function isControl(role: NodeRole): boolean {
  return role === NodeRole.CONTROL;
}
