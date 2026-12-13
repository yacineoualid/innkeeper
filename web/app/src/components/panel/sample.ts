// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Made-up data for the Customer panel prototype (ADR-0016). The real panel
 * reads all of this from the API in milestone P2.
 */

import type { Tone } from "@innkeeper/ui";

/** "Today" in the sample, so due dates read the same on any day. */
export const sampleToday = new Date("2026-12-13T12:00:00Z");

export type ServiceId = "pro" | "starter";

export interface Service {
  id: ServiceId;
  name: string;
  domain: string;
}

export const services: Service[] = [
  { id: "pro", name: "Pro hosting", domain: "harbourbakery.eu" },
  { id: "starter", name: "Starter hosting", domain: "lumenstudio.eu" },
];

export function findService(id: ServiceId): Service {
  const service = services.find((s) => s.id === id);
  if (!service) throw new Error(`unknown service ${id}`);
  return service;
}

export type Health = "online" | "attention" | "down" | "preview";

export const healthBadges: Record<Health, { tone: Tone; label: string }> = {
  online: { tone: "success", label: "Online" },
  attention: { tone: "warning", label: "Needs attention" },
  down: { tone: "danger", label: "Down" },
  preview: { tone: "neutral", label: "Preview" },
};

export interface Site {
  name: string;
  kind: string;
  health: Health;
  detail: string;
}

export interface Usage {
  label: string;
  value: number;
  /** Absent when the plan has no limit. */
  max?: number;
  unit: "GB" | "count";
}

export interface Invoice {
  number: string;
  description: string;
  cents: number;
  /** Due date, YYYY-MM-DD. */
  due: string;
}

export type TicketStatus = "waiting" | "open";

export const ticketBadges: Record<TicketStatus, { tone: Tone; label: string }> = {
  waiting: { tone: "warning", label: "Waiting for you" },
  open: { tone: "info", label: "We are on it" },
};

export interface Ticket {
  id: number;
  subject: string;
  status: TicketStatus;
  updated: string;
}

export interface Step {
  id: string;
  title: string;
  hint: string;
  action: string;
}

export interface ServiceData {
  sites: Site[];
  usage: Usage[];
  invoices: Invoice[];
  tickets: Ticket[];
  steps: Step[];
}

const passkeyStep: Step = {
  id: "passkey",
  title: "Add a second passkey",
  hint: "So you can still sign in if you lose this device.",
  action: "Add passkey",
};

export const sample: Record<ServiceId, ServiceData> = {
  pro: {
    sites: [
      {
        name: "harbourbakery.eu",
        kind: "WordPress",
        health: "online",
        detail: "HTTPS, PHP 8.4, updated 2 days ago",
      },
      {
        name: "shop.harbourbakery.eu",
        kind: "WooCommerce",
        health: "attention",
        detail: "The certificate could not be renewed: the domain points elsewhere.",
      },
      {
        name: "new.harbourbakery.eu",
        kind: "Preview of a Git branch",
        health: "preview",
        detail: "Branch redesign, built 3 hours ago",
      },
    ],
    usage: [
      { label: "Disk space", value: 9.6, max: 10, unit: "GB" },
      { label: "Bandwidth this month", value: 182, max: 500, unit: "GB" },
      { label: "Mailboxes", value: 41, max: 50, unit: "count" },
      { label: "Databases", value: 3, unit: "count" },
    ],
    invoices: [
      {
        number: "INV-2026-0142",
        description: "Pro hosting, yearly",
        cents: 10800,
        due: "2026-12-01",
      },
      {
        number: "INV-2026-0157",
        description: "harbourbakery.eu, one year",
        cents: 959,
        due: "2026-12-20",
      },
    ],
    tickets: [
      {
        id: 4821,
        subject: "Emails to Gmail go to spam",
        status: "waiting",
        updated: "2 hours ago",
      },
      {
        id: 4810,
        subject: "Move my old site from cPanel",
        status: "open",
        updated: "yesterday",
      },
    ],
    steps: [
      passkeyStep,
      {
        id: "email",
        title: "Set up email for harbourbakery.eu",
        hint: "Add the DKIM and DMARC records so your mail is trusted.",
        action: "Set up",
      },
      {
        id: "backups",
        title: "Turn on off-site backups",
        hint: "Daily copies in another data centre.",
        action: "Turn on",
      },
    ],
  },
  starter: {
    sites: [
      {
        name: "lumenstudio.eu",
        kind: "Static site",
        health: "online",
        detail: "HTTPS, deployed from Git 5 days ago",
      },
    ],
    usage: [
      { label: "Disk space", value: 1.2, max: 10, unit: "GB" },
      { label: "Bandwidth this month", value: 12, max: 100, unit: "GB" },
      { label: "Mailboxes", value: 2, max: 5, unit: "count" },
      { label: "Databases", value: 1, max: 1, unit: "count" },
    ],
    invoices: [],
    tickets: [],
    steps: [passkeyStep],
  },
};

/** A customer who has just bought a plan: nothing set up yet. */
export const newCustomer: ServiceData = {
  sites: [],
  usage: [
    { label: "Disk space", value: 0, max: 10, unit: "GB" },
    { label: "Bandwidth this month", value: 0, max: 500, unit: "GB" },
    { label: "Mailboxes", value: 0, max: 50, unit: "count" },
    { label: "Databases", value: 0, unit: "count" },
  ],
  invoices: [],
  tickets: [],
  steps: [
    {
      id: "site",
      title: "Add your first site",
      hint: "Start from WordPress, a Git repository or an empty folder.",
      action: "Add a site",
    },
    {
      id: "move",
      title: "Move a site from another host",
      hint: "Bring a cPanel backup and we move everything for you.",
      action: "Move a site",
    },
    passkeyStep,
  ],
};
