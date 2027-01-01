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
  Purpose,
  S3TargetSchema,
  ServerIdentitySchema,
  type Setup,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  SetupStep,
  TaxRegime,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { defaultRetention } from "./backups.ts";
import { nodeRoles } from "./nodes.ts";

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

/** What the setup asks, one after the other (ADR-0085): six questions at most. */
export type Question = "for" | "servers" | "called" | "emails" | "backups" | "sells";

interface Asked {
  id: Question;
  /** Its name in the list beside the question. */
  name: string;
  /** What it asks, and why, or what comes of it. */
  ask: string;
  why: string;
  /** The steps of the stored answers that are in it. */
  steps: SetupStep[];
}

const all: Asked[] = [
  {
    id: "for",
    name: "What it is for",
    ask: "What is this server for?",
    why: "It decides what you see here, and nothing else.",
    steps: [SetupStep.PURPOSE],
  },
  {
    id: "servers",
    name: "How many servers",
    ask: "How many servers will there be?",
    why: "You can begin with one, whatever you choose. Each other one joins with one command.",
    steps: [SetupStep.HOSTING_MODEL],
  },
  {
    id: "called",
    name: "What it is called",
    ask: "What is it called?",
    why: "Its name, and where the internet reaches it. What the server knows of itself is filled in.",
    steps: [SetupStep.ROLES, SetupStep.IDENTITY],
  },
  {
    id: "emails",
    name: "Emails",
    ask: "How does it write to you?",
    why: "When a site is down, a disk fills up or a backup fails, Innkeeper sends an email, through the relay of your email provider or of a service that sends emails.",
    steps: [SetupStep.EMAIL],
  },
  {
    id: "backups",
    name: "Backups",
    ask: "Where do backups go?",
    why: "Each night, all projects, encrypted. Without them, a broken disk takes everything.",
    steps: [SetupStep.BACKUPS],
  },
  {
    id: "sells",
    name: "Who sells",
    ask: "Who sells?",
    why: "As it will stand on your bills. You can change it at any time, under Seller and taxes.",
    steps: [SetupStep.BUSINESS],
  },
];

/** What somebody installs Innkeeper for, as the setup asks it. */
export type Use = "own" | "clients" | "business";

/** What the answers say that it is for. Clients have logins, and their host bills them somewhere else. */
export function purposeOf(a: SetupAnswers): Use | undefined {
  if (a.purpose === Purpose.COMMERCIAL) return "business";
  if (a.purpose !== Purpose.OWN) return undefined;
  return a.hostingModel === HostingModel.SHARED ? "clients" : "own";
}

/** Writes down what it is for. Only whoever sells is asked how many servers there will be. */
export function setUse(a: SetupAnswers, use: Use): void {
  a.hostingModel =
    use === "own"
      ? HostingModel.SINGLE
      : use === "clients"
        ? HostingModel.SHARED
        : purposeOf(a) === "business"
          ? a.hostingModel
          : HostingModel.SINGLE;
  a.purpose = use === "business" ? Purpose.COMMERCIAL : Purpose.OWN;
}

/** The questions that these answers lead to, in order. */
export function questionsOf(a: SetupAnswers): Asked[] {
  const business = a.purpose === Purpose.COMMERCIAL;
  return all.filter((q) => business || (q.id !== "servers" && q.id !== "sells"));
}

/** The steps that are answered with a question. What nobody is asked is answered with the one before it. */
export function stepsOf(q: Question, a: SetupAnswers): SetupStep[] {
  const steps = all.find((x) => x.id === q)?.steps ?? [];
  const unasked = q === "for" && a.purpose !== Purpose.COMMERCIAL;
  return unasked ? [...steps, SetupStep.HOSTING_MODEL] : steps;
}

/** Whether a question is answered: it was saved, and nothing that setup needs is missing in it. */
export function isAnswered(setup: Pick<Setup, "answers" | "issues">, q: Question): boolean {
  const a = setup.answers;
  return (
    !!a && stepsOf(q, a).every((s) => a.done.includes(s) && !setup.issues.some((i) => i.step === s))
  );
}

/** The question in which something that setup needs is missing. */
export function questionWith(step: SetupStep, a: SetupAnswers): Question {
  return questionsOf(a).find((q) => stepsOf(q.id, a).includes(step))?.id ?? "for";
}

/** Whether nobody answered yet what can wait, so that *Ask me later* is offered. */
export function canWait(q: Question, stored: SetupAnswers | undefined): boolean {
  switch (q) {
    case "emails":
      return !stored?.email?.host;
    case "backups":
      return !hasPlace(stored);
    case "sells":
      return !stored?.business?.legalName;
    default:
      return false;
  }
}

/** Takes back what was typed for a question that somebody wants to answer later. */
export function leaveOpen(a: SetupAnswers, q: Question): void {
  if (q === "emails") {
    a.email = create(EmailRelaySchema);
    a.watchdogUrl = "";
  }
  if (q === "backups") a.backups = create(BackupsSchema, { target: BackupTarget.NONE });
  if (q === "sells") a.business = create(BusinessSchema);
}

/** Whether backups go somewhere. */
export function hasPlace(a: SetupAnswers | undefined): boolean {
  const target = a?.backups?.target ?? BackupTarget.UNSPECIFIED;
  return target === BackupTarget.LOCAL || target === BackupTarget.S3;
}

/** What was answered, in a few words. */
export function answerTo(q: Question, a: SetupAnswers): string {
  const id = a.identity;
  switch (q) {
    case "for": {
      const use = purposeOf(a);
      return use
        ? { own: "Your own sites", clients: "Sites of clients", business: "You sell hosting" }[use]
        : "";
    }
    case "servers":
      return a.hostingModel === HostingModel.SHARED ? "Several, in time" : "Only this one";
    case "called":
      return (
        (panelAddress(id?.panelDomain ?? "") === "own" && id?.panelDomain) ||
        id?.hostname ||
        id?.publicIpv4 ||
        id?.publicIpv6 ||
        ""
      );
    case "emails":
      return a.email?.host ? `Through ${a.email.host}` : "Later";
    case "backups":
      switch (a.backups?.target) {
        case BackupTarget.LOCAL:
          return "To a disk of this server";
        case BackupTarget.S3:
          return "To a bucket";
        default:
          return "Later";
      }
    case "sells":
      return a.business?.legalName || "Later";
  }
}

/** What the panel's address is: none, a name of the free service, or a domain of one's own. */
export function panelAddress(host: string): "none" | "free" | "own" {
  if (!host || host === "localhost" || /^[\d.]+$|:/.test(host)) return "none";
  return host.endsWith(".sslip.io") ? "free" : "own";
}

/** The relay's port when none is given. */
export const relayPort = 587;

/** A choice of a radio group: its value, label and a line of help. */
export interface Choice<T> {
  value: T;
  label: string;
  hint?: string;
}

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
  {
    value: BackupTarget.LOCAL,
    label: "A disk of this server",
    hint: "Better than nothing. It is gone with the server.",
  },
  {
    value: BackupTarget.S3,
    label: "A bucket at another place",
    hint: "Any service that speaks S3. That is what we would take.",
  },
  {
    value: BackupTarget.NONE,
    label: "Nowhere",
    hint: "Each site can be lost for good.",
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
  a.backups.keep ??= create(BackupRetentionSchema, defaultRetention);
  a.business ??= create(BusinessSchema);
  a.ai ??= create(AISettingsSchema);

  // Once setup is finished, the roles are fixed: a server set up from a file of answers that says
  // none keeps those it has.
  if (a.roles.length === 0 && !setup.finishedAt) {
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
