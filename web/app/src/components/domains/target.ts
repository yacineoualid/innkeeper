// SPDX-License-Identifier: AGPL-3.0-only

import { type DomainTarget, type OwnDomain, OwnDomainState } from "@innkeeper/api";

/** Where a domain leads, as part of a sentence. */
export const targetText = (t: DomainTarget) =>
  t.projectId ? `the project ${t.projectName}` : t.nameServers.join(", ");

/**
 * Whether something happens to it by itself, and soon, so that it is worth looking again. One that
 * waits for its owners does not go on before they do.
 */
export const isMoving = (d: OwnDomain) =>
  (d.state === OwnDomainState.COMING && !d.move?.needs) ||
  (d.comesBack && !d.late) ||
  (!!d.to && !d.toBy && !d.late);

/** Name servers, as somebody enters them. */
export const serversOf = (text: string) =>
  text
    .split(/[\s,;]+/)
    .map((line) => line.trim())
    .filter(Boolean);
