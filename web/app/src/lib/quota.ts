// SPDX-License-Identifier: AGPL-3.0-only

import { type GetQuotasResponse, QuotaState } from "@innkeeper/api";

/** Whether the server waits for a restart to turn its disk limits on or off. */
export const needsRestart = (s: QuotaState) =>
  s === QuotaState.RESTART_TO_TURN_ON || s === QuotaState.RESTART_TO_TURN_OFF;

/** Whether somebody asked for disk limits, whatever became of it. */
export const isWanted = (q: Pick<GetQuotasResponse, "state">) =>
  q.state === QuotaState.ON || q.state === QuotaState.RESTART_TO_TURN_ON;

/** How long a server may be away before it is said that something is wrong. */
export const restartLimit = 10 * 60_000;
