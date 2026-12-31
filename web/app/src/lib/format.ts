// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

/** A date and time for people, or the fallback if ts is unset. */
export function formatTime(ts: Timestamp | undefined, fallback = "never"): string {
  return ts ? dateTime.format(timestampDate(ts)) : fallback;
}

const calendarDate = new Intl.DateTimeFormat(undefined, { dateStyle: "long", timeZone: "UTC" });

/** A calendar date for people, such as 31 December 2026. The date is read
 * in UTC, where such dates are kept. */
export function formatDate(ts: Timestamp): string {
  return calendarDate.format(timestampDate(ts));
}

/** A calendar date such as 2026-12-31, for people. */
export const formatDay = (day: string) => calendarDate.format(new Date(`${day}T00:00:00Z`));

/** An amount in euros for people, such as "€12.99". */
export function formatMoney(cents: number, locale?: string): string {
  return new Intl.NumberFormat(locale, { style: "currency", currency: "EUR" }).format(cents / 100);
}

/** Text with a capital first letter. */
export const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

/** Text as a sentence: a capital first letter and a full stop at the end. */
export function sentence(text: string): string {
  const s = capital(text.trim());
  return s === "" || /[.!?]$/.test(s) ? s : `${s}.`;
}

const browsers: [RegExp, string][] = [
  [/Edg\//, "Edge"],
  [/OPR\/|Opera/, "Opera"],
  [/Firefox\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];
const systems: [RegExp, string][] = [
  [/iPhone|iPad|iPod/, "iOS"],
  [/Android/, "Android"],
  [/Windows/, "Windows"],
  [/Mac OS X|Macintosh/, "macOS"],
  [/CrOS/, "ChromeOS"],
  [/Linux/, "Linux"],
];

/** A short description of a User-Agent header, such as "Firefox on Linux". */
export function describeUserAgent(ua: string): string {
  const browser = browsers.find(([re]) => re.test(ua))?.[1];
  const system = systems.find(([re]) => re.test(ua))?.[1];
  if (browser && system) return `${browser} on ${system}`;
  return browser ?? system ?? (ua ? "Unknown browser" : "Unknown device");
}

const words = "No One Two Three Four Five Six Seven Eight Nine Ten Eleven Twelve".split(" ");

/** A number as people write it in a sentence. */
export const inWords = (n: number) => words[n] ?? n.toLocaleString("en");
