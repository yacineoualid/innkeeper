// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ComposeFinding,
  ComposeFindingKind,
  type ComposeService,
  type EnvironmentVariable,
} from "@innkeeper/api";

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
