// SPDX-License-Identifier: AGPL-3.0-only

import {
  type CatalogApp,
  type CatalogLanguage,
  type CatalogOrigin,
  InstallationState,
  type Site,
  type SiteInstallation,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { sentence } from "./format.ts";
import { formatBytes } from "./nodes.ts";

/** What an app of the catalogue takes, such as "About 700 MiB of memory and 1.8 GiB of disk space". */
export function describeNeeds(app: Pick<CatalogApp, "memoryBytes" | "diskBytes">): string {
  const memory = app.memoryBytes > 0n ? `${formatBytes(app.memoryBytes)} of memory and ` : "";
  return `About ${memory}${formatBytes(app.diskBytes)} of disk space`;
}

/**
 * What an app needs and there is not enough of, in sentences. A free space
 * of 0 is not known: the server did not say. The project's own is what its
 * limit leaves, and undefined without a limit that holds.
 */
export function shortages(
  app: Pick<CatalogApp, "name" | "memoryBytes" | "diskBytes">,
  memoryLimit: bigint,
  freeDisk: bigint,
  ownDisk?: bigint,
): string[] {
  const out: string[] = [];
  if (memoryLimit > 0n && memoryLimit < app.memoryBytes) {
    out.push(
      `This project may use ${formatBytes(memoryLimit)} of memory, and ${app.name} needs about ${formatBytes(app.memoryBytes)}. Raise the project's limit first, or it will be stopped again and again.`,
    );
  }
  if (ownDisk !== undefined && ownDisk < app.diskBytes) {
    out.push(
      `This project has ${formatBytes(ownDisk)} of its disk space left, and ${app.name} needs about ${formatBytes(app.diskBytes)}. Raise the project's limit first, or delete what is not needed.`,
    );
  }
  if (freeDisk > 0n && freeDisk < app.diskBytes) {
    out.push(
      `The server has ${formatBytes(freeDisk)} of free disk space, and ${app.name} needs about ${formatBytes(app.diskBytes)}.`,
    );
  }
  return out;
}

/** Where a site is: its primary domain, or else its preview; undefined if it has neither. */
export function siteAddress(
  site: Pick<Site, "domains" | "previewDomain"> | undefined,
): string | undefined {
  const host = site?.domains.find((d) => d.primary)?.name || site?.previewDomain;
  return host ? `https://${host}` : undefined;
}

/** The App sites that a container app serves. */
export function sitesOf<T extends Pick<Site, "appContainer">>(sites: T[], appId: string): T[] {
  return sites.filter((s) => s.appContainer?.appId === appId);
}

/** What the panel says of a newer file in the catalogue; undefined without one. */
export function describeUpgrade(
  origin: CatalogOrigin | undefined,
): { text: string; canApply: boolean } | undefined {
  if (!origin?.upgrade) return undefined;
  const notes = origin.upgrade.notes ? ` ${origin.upgrade.notes}` : "";
  return origin.changed
    ? {
        text: `The catalogue has a newer file for this app.${notes} You changed this app's file, so make the same change in yours.`,
        canApply: false,
      }
    : { text: `The catalogue has a newer file for this app.${notes}`, canApply: true };
}

/** How far an app is on its way into a site: a short label, a sentence, and what it printed when it failed. */
export function describeInstallation(i: Pick<SiteInstallation, "appName" | "state" | "message">): {
  label: string;
  tone: Tone;
  text: string;
  output: string[];
} {
  if (i.state === InstallationState.FAILED) {
    const [first = "", ...output] = i.message.split("\n");
    return {
      label: `${i.appName} not installed`,
      tone: "danger",
      text: `${i.appName} could not be installed. ${first.trim() ? sentence(first) : "The server gave no details."}`,
      output,
    };
  }
  const step = i.state === InstallationState.RUNNING ? i.message.trim() : "";
  return {
    label: `Installing ${i.appName}`,
    tone: "info",
    text: `${i.appName} is being installed. ${step || "The server gets ready for it."}`,
    output: [],
  };
}

/** How far a copy of a WordPress site is, in the words of its server (ADR-0087). */
export function describeCopying(site: { installation?: SiteInstallation }): {
  failed: boolean;
  text: string;
} {
  const i = site.installation;
  const step = i?.state === InstallationState.RUNNING ? i.message.trim() : "";
  return {
    failed: i?.state === InstallationState.FAILED,
    text: step || "The server gets ready for it.",
  };
}

/** The app's language that fits the browser's best: the same country, or else the same language, or its first. */
export function suggestLanguage(languages: CatalogLanguage[], browser: string): string {
  const [language = "", country = ""] = browser.toLowerCase().split("-");
  const codes = languages.map((l) => l.code);
  const same = codes.filter((c) => c.toLowerCase().split("_")[0] === language);
  return (
    same.find((c) => c.toLowerCase() === `${language}_${country}`) ??
    // The language's own country first, such as fr_FR for fr-CH.
    same.find((c) => c === language || c.toLowerCase() === `${language}_${language}`) ??
    same[0] ??
    codes[0] ??
    ""
  );
}

/** A user name made of an e-mail address, by the rules of the server; "" if nothing is left of it. */
export function suggestUserName(email: string): string {
  const name = (email.split("@")[0] ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, ".")
    .replace(/^\.|\.$/g, "");
  return name.length >= 3 && name.length <= 60 ? name : "";
}
