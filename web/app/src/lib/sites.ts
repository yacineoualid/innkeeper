// SPDX-License-Identifier: AGPL-3.0-only

import { ConnectError } from "@connectrpc/connect";
import {
  type DomainBesideOthers,
  DomainBesideOthersSchema,
  type DomainProof,
  DomainProofSchema,
  InstallationState,
  type PhpSettings,
  type PhpVersion,
  type Site,
  SiteKind,
  SiteState,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatDate, sentence } from "./format.ts";

/** Site names: 3 to 32 lowercase letters, digits and hyphens (ADR-0020). */
export const siteNamePattern = /^[a-z][a-z0-9-]{1,30}[a-z0-9]$/;

/** Why name cannot be a site's name, or undefined if it can. */
export function checkSiteName(name: string): string | undefined {
  if (name === "") return "Enter a name for the site.";
  if (!siteNamePattern.test(name)) {
    return "Use 3 to 32 lowercase letters, digits and hyphens, starting with a letter.";
  }
  return undefined;
}

/**
 * What somebody else has beside a domain, if that is why it was refused. Only
 * staff are told, who can allow it.
 */
export function besideOthers(error: unknown): DomainBesideOthers | undefined {
  return error instanceof ConnectError ? error.findDetails(DomainBesideOthersSchema)[0] : undefined;
}

/** What shows that a domain is one's own, if somebody else has entered it and never showed that. */
export function domainProof(error: unknown): DomainProof | undefined {
  return error instanceof ConnectError ? error.findDetails(DomainProofSchema)[0] : undefined;
}

const states: Record<SiteState, { label: string; tone: Tone; detail: string }> = {
  [SiteState.UNSPECIFIED]: { label: "Unknown", tone: "neutral", detail: "" },
  [SiteState.WAITING]: {
    label: "Waiting",
    tone: "neutral",
    detail: "Innkeeper is about to send the site to its server.",
  },
  [SiteState.APPLYING]: {
    label: "Applying",
    tone: "info",
    detail: "Waiting for its server to apply the latest change.",
  },
  [SiteState.READY]: {
    label: "Ready",
    tone: "success",
    detail: "Served over HTTPS on its domains once they point at the server.",
  },
  [SiteState.DEGRADED]: { label: "Degraded", tone: "warning", detail: "" },
  [SiteState.FAILED]: { label: "Failed", tone: "danger", detail: "" },
};

const moving = new Set([SiteState.WAITING, SiteState.APPLYING]);

/**
 * How often to refresh a project's sites, in milliseconds: often while one
 * is being applied, so its new state shows as soon as the server reports it.
 */
export function siteRefreshInterval(sites: Pick<Site, "state" | "installation">[]): number {
  const busy = sites.some(
    (s) =>
      moving.has(s.state) || (s.installation && s.installation.state !== InstallationState.FAILED),
  );
  return busy ? 3_000 : 15_000;
}

/** Whether the site's server has its last change. */
export function serverHasSite(site: Pick<Site, "state">): boolean {
  return !moving.has(site.state);
}

/** How long a site's pages can be kept, in seconds; 0 for not at all (ADR-0032). */
export const cacheTimes: readonly number[] = [0, 10, 60, 600, 3600];

/** Such as "10 minutes". */
export function cacheTime(seconds: number): string {
  if (seconds === 3600) return "an hour";
  if (seconds === 60) return "a minute";
  return seconds % 60 === 0 ? `${seconds / 60} minutes` : `${seconds} seconds`;
}

/**
 * Where a site that is closed to visitors lets a browser in. The key and
 * the page to show then go after the #, which browsers keep to themselves.
 */
export function closedSiteAddress(res: { url: string; key: string; path: string }): string {
  return `${res.url}#${new URLSearchParams({ key: res.key, to: res.path })}`;
}

/** A label, a tone and a sentence for a site's state, with the server's message if any. */
export function describeSiteState(site: Pick<Site, "state" | "reason" | "message">): {
  label: string;
  tone: Tone;
  detail: string;
} {
  const s = states[site.state] ?? states[SiteState.UNSPECIFIED];
  // The page says it of the whole project already.
  if (site.reason === "Suspended") return { label: "Suspended", tone: "neutral", detail: "" };
  if (site.state === SiteState.DEGRADED || site.state === SiteState.FAILED) {
    const msg = site.message ? sentence(site.message) : "The server gave no details.";
    return { ...s, detail: site.reason ? `${msg} (${site.reason})` : msg };
  }
  return s;
}

/** What a site runs, in a word or two: "Static", "PHP 8.4" or "App: api". */
export function kindLabel(site: Pick<Site, "kind" | "phpVersion" | "appName">): string {
  if (site.kind === SiteKind.PHP) return `PHP ${site.phpVersion}`;
  if (site.kind === SiteKind.APP) return site.appName ? `App: ${site.appName}` : "App";
  return "Static";
}

/** A path with its "." and ".." parts and doubled slashes resolved, as the server reads it. */
function cleanPath(p: string): string {
  const out: string[] = [];
  for (const part of p.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return `/${out.join("/")}`;
}

/**
 * Why a path route's prefix cannot be used, or undefined if it can: the
 * server's rule (ADR-0025). It starts with a slash, is not the root, is a
 * clean path, and has printable ASCII only, without ?, #, % or a backslash.
 */
export function checkPathPrefix(prefix: string): string | undefined {
  if (prefix === "") return "Enter a path, such as /api.";
  if (
    !prefix.startsWith("/") ||
    prefix === "/" ||
    prefix.length > 256 ||
    cleanPath(prefix) !== prefix
  ) {
    return "A path starts with a slash and does not end with one, such as /api.";
  }
  if (/[^\x21-\x7e]|[?#%\\]/.test(prefix)) {
    return "A path has the characters a web address allows, without spaces, ?, #, % or \\.";
  }
  return undefined;
}

/** A PHP version as the version list shows it. */
export function phpVersionLabel(
  v: Pick<PhpVersion, "version" | "isDefault" | "securitySupported">,
): string {
  if (!v.securitySupported) return `${v.version}, no security fixes`;
  return v.isDefault ? `${v.version} (default)` : v.version;
}

/** Why a version should be avoided, or undefined if it is supported. */
export function phpVersionWarning(
  v: Pick<PhpVersion, "version" | "securitySupported" | "securitySupportUntil"> | undefined,
): string | undefined {
  if (!v || v.securitySupported) return undefined;
  const since = v.securitySupportUntil ? ` since ${formatDate(v.securitySupportUntil)}` : "";
  return `The PHP project has fixed no security problems in PHP ${v.version}${since}. Use it only for an old site that cannot move to a newer version yet.`;
}

/** The ranges of the PHP settings, as the server checks them (ADR-0021). */
export const phpLimits = {
  memoryLimitMib: { min: 32, max: 4096 },
  uploadMaxMib: { min: 1, max: 2048 },
  maxExecutionSeconds: { min: 1, max: 3600 },
} as const;

/** Why the settings cannot be saved, or undefined if they can. */
export function checkPhpSettings(
  s: Pick<PhpSettings, "memoryLimitMib" | "uploadMaxMib" | "maxExecutionSeconds">,
): string | undefined {
  const { memoryLimitMib: m, uploadMaxMib: u, maxExecutionSeconds: t } = phpLimits;
  if (!(s.memoryLimitMib >= m.min && s.memoryLimitMib <= m.max)) {
    return `Use a memory limit of ${m.min} to ${m.max} MiB.`;
  }
  if (!(s.uploadMaxMib >= u.min && s.uploadMaxMib <= u.max)) {
    return `Use an upload size of ${u.min} to ${u.max} MiB.`;
  }
  if (!(s.maxExecutionSeconds >= t.min && s.maxExecutionSeconds <= t.max)) {
    return `Use an execution time of ${t.min} to ${t.max} seconds.`;
  }
  return undefined;
}
