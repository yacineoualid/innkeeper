// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ComposeFinding,
  ComposeFindingKind,
  type ComposeService,
  type ContainerApp,
  ContainerServiceState,
  type EnvironmentVariable,
  type ImageUpdate,
  ImageUpdateState,
  ProcessState,
  type VolumeSize,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatDate, formatTime, sentence } from "./format.ts";
import { formatBytes } from "./nodes.ts";

// A project's container apps: Compose files whose services its server runs
// (ADR-0026).

/** Findings that say the same of several services, together. */
export interface FindingGroup {
  services: string[];
  key: string;
  message: string;
}

/** The findings of a kind, with those that differ only in the service put together. */
export function groupFindings(
  findings: Pick<ComposeFinding, "kind" | "service" | "key" | "message">[],
  kind: ComposeFindingKind,
): FindingGroup[] {
  const groups = new Map<string, FindingGroup>();
  for (const f of findings) {
    if (f.kind !== kind) continue;
    const id = `${f.service ? 1 : 0}\n${f.key}\n${f.message}`;
    const group = groups.get(id);
    if (group) group.services.push(f.service);
    else
      groups.set(id, {
        services: f.service ? [f.service] : [],
        key: f.key,
        message: f.message,
      });
  }
  return [...groups.values()];
}

export const refusedFindings = (f: ComposeFinding[]) =>
  groupFindings(f, ComposeFindingKind.REFUSED);
export const noEffectFindings = (f: ComposeFinding[]) =>
  groupFindings(f, ComposeFindingKind.NO_EFFECT);

/** An image's name as people write it: postgres:16 for docker.io/library/postgres:16. */
export function shortImage(image: string): string {
  return image.replace(/^docker\.io\/(library\/)?/, "");
}

/** Where a folder that an app's file names is, from the project's home. */
export function appFolder(app: string, folder: string): string {
  return `~/containers/${app}${folder ? `/${folder}` : ""}`;
}

/** The named volumes of an app's services, once each. */
export function appVolumes(services: Pick<ComposeService, "volumes">[]): string[] {
  return [...new Set(services.flatMap((s) => s.volumes))].sort();
}

const serviceStates: Record<ContainerServiceState, { label: string; tone: Tone } | undefined> = {
  // Its server has not said anything of it yet.
  [ContainerServiceState.UNSPECIFIED]: undefined,
  [ContainerServiceState.STOPPED]: { label: "Stopped", tone: "neutral" },
  [ContainerServiceState.WAITING]: { label: "Waiting", tone: "info" },
  [ContainerServiceState.STARTING]: { label: "Starting", tone: "info" },
  [ContainerServiceState.RUNNING]: { label: "Running", tone: "success" },
  [ContainerServiceState.UNHEALTHY]: { label: "Unhealthy", tone: "warning" },
  [ContainerServiceState.RESTARTING]: { label: "Restarting", tone: "warning" },
  [ContainerServiceState.FINISHED]: { label: "Finished", tone: "neutral" },
  [ContainerServiceState.FAILED]: { label: "Failed", tone: "danger" },
};

/** A label and a tone for how a service does, if its server said so. */
export function describeServiceState(
  state: ContainerServiceState,
): { label: string; tone: Tone } | undefined {
  return serviceStates[state];
}

// The app's reasons that its services' own messages tell in full.
const serviceReasons = new Set([
  "PortTaken",
  "ServiceStopped",
  "Restarting",
  "Unhealthy",
  "Waiting",
  "Starting",
]);

/** Whether the services' own messages say what is wrong with their app. */
export function toldByServices(
  app: Pick<ContainerApp, "reason"> & { services: Pick<ComposeService, "message">[] },
): boolean {
  return serviceReasons.has(app.reason) && app.services.some((s) => s.message !== "");
}

/**
 * The service whose last output its server sent with the app's message: the
 * first that failed, or else the first that restarts.
 */
export function outputOwner(
  services: Pick<ComposeService, "name" | "state">[],
): string | undefined {
  for (const state of [ContainerServiceState.FAILED, ContainerServiceState.RESTARTING]) {
    const s = services.find((s) => s.state === state);
    if (s) return s.name;
  }
  return undefined;
}

const movingServices = new Set([
  ContainerServiceState.WAITING,
  ContainerServiceState.STARTING,
  ContainerServiceState.RESTARTING,
]);

/** How often to refresh a project's container apps: often while one starts or stops. */
export function containerRefreshInterval(
  apps: (Pick<ContainerApp, "state" | "reason"> & {
    services: Pick<ComposeService, "state">[];
    imageUpdate?: Pick<ImageUpdate, "state">;
  })[],
): number {
  const moving = apps.some(
    (a) =>
      a.state === ProcessState.WAITING ||
      a.state === ProcessState.APPLYING ||
      a.reason === "Downloading" ||
      a.reason === "Stopping" ||
      a.reason === "Restoring" ||
      a.imageUpdate?.state === ImageUpdateState.RUNNING ||
      a.services.some((s) => movingServices.has(s.state)),
  );
  return moving ? 3_000 : 15_000;
}

/** The image that a service runs, such as "sha256:0123456789ab, made December 1, 2026"; "" if not known. */
export function describeImage(s: Pick<ComposeService, "imageDigest" | "imageCreatedAt">): string {
  if (!s.imageDigest) return "";
  // As much of a digest as registries show.
  const digest = s.imageDigest.replace(/^(sha256:[0-9a-f]{12})[0-9a-f]+$/, "$1");
  return s.imageCreatedAt ? `${digest}, made ${formatDate(s.imageCreatedAt)}` : digest;
}

/** How the last update of an app's images goes or went; undefined without one. */
export function describeImageUpdate(
  u: Pick<ImageUpdate, "state" | "at" | "message" | "services"> | undefined,
): { tone: "info" | "success" | "danger"; text: string } | undefined {
  switch (u?.state) {
    case ImageUpdateState.RUNNING:
      return {
        tone: "info",
        text: "The server downloads the newest images. The app runs on meanwhile.",
      };
    case ImageUpdateState.DONE:
      return {
        tone: "success",
        text:
          u.services.length === 0
            ? `The app has the newest images, checked ${formatTime(u.at)}.`
            : `Newer images for ${u.services.join(", ")}, ${formatTime(u.at)}.`,
      };
    case ImageUpdateState.FAILED:
      return {
        tone: "danger",
        text: `The images were not updated, ${formatTime(u.at)}, and the app runs on with those it had. ${sentence(u.message)}`,
      };
    default:
      return undefined;
  }
}

/** Volumes as people read them, with their sizes where they are known. */
export function describeVolumes(
  names: string[],
  sizes: Pick<VolumeSize, "name" | "sizeBytes">[] = [],
): string {
  const size = new Map(sizes.map((s) => [s.name, s.sizeBytes]));
  return names
    .map((n) => {
      const bytes = size.get(n);
      return bytes === undefined ? n : `${n} (${formatBytes(bytes)})`;
    })
    .join(", ");
}

/** Whether a new variable of that name is probably a secret. */
export function looksSecret(name: string): boolean {
  return /pass|secret|token|key|credential|dsn/i.test(name);
}

/** What someone typed for a variable. */
export interface VariableDraft {
  value: string;
  secret: boolean;
}

/** The changes to an app's variables, as the API takes them. */
export interface VariableChanges {
  setVariables: { name: string; value: string; secret: boolean }[];
  removeVariables: string[];
}

/**
 * The changes that drafts make to the saved variables. An empty value
 * leaves a saved secret as it is, as its value is not shown, and removes a
 * setting.
 */
export function variableChanges(
  saved: Pick<EnvironmentVariable, "name" | "value" | "secret">[],
  drafts: Record<string, VariableDraft>,
  removed: string[],
): VariableChanges {
  const before = new Map(saved.map((v) => [v.name, v]));
  const changes: VariableChanges = {
    setVariables: [],
    removeVariables: removed.filter((name) => before.has(name)),
  };
  for (const [name, draft] of Object.entries(drafts)) {
    if (removed.includes(name)) continue;
    const old = before.get(name);
    if (draft.value === "") {
      if (old && !old.secret) changes.removeVariables.push(name);
    } else if (!old || old.secret || draft.secret || old.value !== draft.value) {
      changes.setVariables.push({ name, ...draft });
    }
  }
  return changes;
}
