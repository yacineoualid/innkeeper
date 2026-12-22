// SPDX-License-Identifier: AGPL-3.0-only

import type { CatalogApp, CatalogOrigin, Site } from "@innkeeper/api";
import { formatBytes } from "./nodes.ts";

/** What an app of the catalogue takes, such as "About 700 MiB of memory and 1.8 GiB of disk space". */
export function describeNeeds(app: Pick<CatalogApp, "memoryBytes" | "diskBytes">): string {
  return `About ${formatBytes(app.memoryBytes)} of memory and ${formatBytes(app.diskBytes)} of disk space`;
}

/**
 * What an app needs and there is not enough of, in sentences. A free space
 * of 0 is not known: the server did not say.
 */
export function shortages(
  app: Pick<CatalogApp, "name" | "memoryBytes" | "diskBytes">,
  memoryLimit: bigint,
  freeDisk: bigint,
): string[] {
  const out: string[] = [];
  if (memoryLimit > 0n && memoryLimit < app.memoryBytes) {
    out.push(
      `This project may use ${formatBytes(memoryLimit)} of memory, and ${app.name} needs about ${formatBytes(app.memoryBytes)}. Raise the project's limit first, or it will be stopped again and again.`,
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
