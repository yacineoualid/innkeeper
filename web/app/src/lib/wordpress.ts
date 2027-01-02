// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import type {
  ReadWordPressJobResponse,
  WordPress,
  WordPressExtension,
  WordPressJob,
} from "@innkeeper/api";
import { WordPressJobKind, WordPressJobState } from "@innkeeper/api";
import { closedSiteAddress } from "./sites.ts";

/** One thing of a site's WordPress that has a newer version. */
export interface Update {
  /** Unique among a site's updates. */
  id: string;
  label: string;
  /** From which version to which, if it says so. */
  versions?: string;
}

const extensions = (kind: string, list: WordPressExtension[]): Update[] =>
  list
    .filter((e) => e.newVersion)
    .map((e) => ({
      id: `${kind}:${e.name}`,
      label: `${e.title} (${kind}${e.active ? "" : ", not in use"})`,
      versions: `${e.version} to ${e.newVersion}`,
    }));

/** The updates there are, WordPress itself first. */
export function wordPressUpdates(wp: WordPress): Update[] {
  return [
    ...(wp.newVersion
      ? [{ id: "core", label: "WordPress", versions: `${wp.version} to ${wp.newVersion}` }]
      : []),
    ...extensions("plugin", wp.plugins),
    ...extensions("theme", wp.themes),
    ...(wp.translations ? [{ id: "translations", label: "Translations" }] : []),
  ];
}

/** What to ask the server for, from the updates that were chosen. */
export function updateRequest(chosen: Update[]) {
  const names = (kind: string) =>
    chosen.flatMap((u) => (u.id.startsWith(`${kind}:`) ? [u.id.slice(kind.length + 1)] : []));
  return {
    core: chosen.some((u) => u.id === "core"),
    translations: chosen.some((u) => u.id === "translations"),
    plugins: names("plugin"),
    themes: names("theme"),
  };
}

export const jobRuns = (job?: WordPressJob) => job?.state === WordPressJobState.RUNNING;

const jobNames: Record<
  WordPressJobKind,
  { running: string; name: string; done: string; back?: string; failed?: string }
> = {
  [WordPressJobKind.UNSPECIFIED]: {
    running: "Changing WordPress",
    name: "change",
    done: "WordPress was changed.",
  },
  [WordPressJobKind.UPDATE]: {
    running: "Updating",
    name: "update",
    done: "The update is done, and the site works.",
  },
  [WordPressJobKind.UNDO]: {
    running: "Putting the copy back",
    name: "undoing",
    done: "The site is back as it was when the copy was made.",
  },
  [WordPressJobKind.MOVE]: {
    running: "Moving WordPress",
    name: "move",
    done: "WordPress lives at the site's address now.",
  },
  [WordPressJobKind.BRING]: {
    running: "Bringing the changes from the copy",
    name: "change",
    done: "What was changed in the copy is here now, and the site works.",
    back: "The changes from the copy did not fit, so the site is back as it was",
    failed: "Nothing came from the copy",
  },
  [WordPressJobKind.OFF]: {
    running: "Turning it off",
    name: "change",
    done: "It is turned off, and the site works. You can turn it on again in WordPress.",
    back: "The site did not work without it, so it is on again",
  },
};

/** What a change to WordPress does or did, in words. */
export function describeJob(job: WordPressJob): {
  tone: "info" | "success" | "warning" | "danger";
  title: string;
  text: string;
} {
  const { running, name, done, back, failed } =
    jobNames[job.kind] ?? jobNames[WordPressJobKind.UNSPECIFIED];
  switch (job.state) {
    case WordPressJobState.RUNNING:
      return { tone: "info", title: running, text: "This can take a few minutes." };
    case WordPressJobState.SUCCEEDED:
      // It may have a word on a site that did not work before either.
      return job.message
        ? { tone: "warning", title: `The ${name} is done`, text: job.message }
        : { tone: "success", title: "Done", text: done };
    case WordPressJobState.PUT_BACK:
      return {
        tone: "warning",
        title: back ?? `The ${name} broke the site, so it is back as it was`,
        text: job.message,
      };
    default:
      return {
        tone: "danger",
        title: failed ?? `The ${name} failed`,
        text: job.message || "The server gave no details.",
      };
  }
}

/** Whether a job ended with something to say, in the last day. */
export function isNews(job: WordPressJob, now = Date.now()): boolean {
  if (!job.message || !job.endedAt) return false;
  return now - timestampDate(job.endedAt).getTime() < 24 * 60 * 60_000;
}

/**
 * Whether there is a copy worth putting back: one that the site is not
 * already back to.
 */
export function canUndo(res?: ReadWordPressJobResponse): boolean {
  const { job, copyMadeAt } = res ?? {};
  if (!copyMadeAt || !job || jobRuns(job)) return false;
  return (
    job.state !== WordPressJobState.PUT_BACK &&
    !(job.kind === WordPressJobKind.UNDO && job.state === WordPressJobState.SUCCEEDED)
  );
}

/**
 * The page that signs a browser in. Its ticket goes after the #, which
 * browsers keep to themselves. A site that is closed to visitors takes its
 * key first, and then goes there.
 */
export function signInAddress(res: {
  url: string;
  ticket: string;
  openUrl: string;
  openKey: string;
}): string {
  const page = `${res.url}#${res.ticket}`;
  if (!res.openUrl) return page;
  const { pathname, hash } = new URL(page);
  return closedSiteAddress({ url: res.openUrl, key: res.openKey, path: pathname + hash });
}

/** Whether a site could not be read because the server reads others just now. */
export function isBusy(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.ResourceExhausted;
}
