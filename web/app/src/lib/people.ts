// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import type { PersonRole } from "@innkeeper/api";

/** What somebody may do, in the words of whoever lets them in. */
export interface May {
  label: string;
  hint: string;
}

const inCustomer: Record<string, May> = {
  owner: { label: "Everything, and the bills", hint: "Orders, pays, and lets others in" },
  member: { label: "Everything, but not the bills", hint: "All sites, mail, files and backups" },
  read_only: { label: "Only look", hint: "No files, no passwords, and nothing changes" },
};

/** What a role lets people do who are in a customer. One that has no words here says it in the server's. */
export const mayDo = (r: Pick<PersonRole, "id" | "name" | "description">): May =>
  inCustomer[r.id] ?? { label: r.name, hint: r.description };

const asGuest: Record<string, May> = {
  member: {
    label: "Work in it",
    hint: "Its sites, mail, files and backups, and nothing else here",
  },
  read_only: { label: "Only look", hint: "No files, no passwords, and nothing changes" },
};

/** The same for a guest, who gets into one project only. */
export const guestMayDo = (r: Pick<PersonRole, "id" | "name" | "description">): May =>
  asGuest[r.id] ?? { label: r.name, hint: r.description };

/** What the list says that a guest may do. */
export function guestIn(role: PersonRole | undefined, project: string): string {
  if (role?.id === "read_only") return `Only look at ${project}`;
  if (!role || role.id === "member") return `Only the project ${project}`;
  return `${role.name}, only in ${project}`;
}

const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** A day in a sentence: "12 December", and with its year if that is another one. */
export const dayIn = (at: Date, now = new Date()) =>
  at.toLocaleDateString(undefined, {
    day: "numeric",
    month: "long",
    year: at.getFullYear() === now.getFullYear() ? undefined : "numeric",
  });

/** When somebody was here last: "Here today", "Here yesterday", "Here on 12 December". */
export function hereWhen(last: Timestamp | undefined, now = new Date()): string {
  if (!last) return "Not here yet";
  const at = timestampDate(last);
  const days = Math.round((midnight(now) - midnight(at)) / 86_400_000);
  if (days <= 0) return "Here today";
  return days === 1 ? "Here yesterday" : `Here on ${dayIn(at, now)}`;
}

/** When somebody was asked in, within a sentence. */
export function askedWhen(at: Timestamp | undefined, now = new Date()): string {
  if (!at) return "";
  const days = Math.round((midnight(now) - midnight(timestampDate(at))) / 86_400_000);
  return days <= 0 ? "today" : days === 1 ? "yesterday" : `on ${dayIn(timestampDate(at), now)}`;
}
