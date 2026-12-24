// SPDX-License-Identifier: AGPL-3.0-only

import { type GetQuotasResponse, QuotaState } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

const states: Record<QuotaState, { label: string; tone: Tone }> = {
  [QuotaState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [QuotaState.APPLYING]: { label: "Getting ready", tone: "neutral" },
  [QuotaState.OFF]: { label: "Off", tone: "neutral" },
  [QuotaState.RESTART_TO_TURN_ON]: { label: "Off until a restart", tone: "warning" },
  [QuotaState.ON]: { label: "On", tone: "success" },
  [QuotaState.RESTART_TO_TURN_OFF]: { label: "On until a restart", tone: "warning" },
  [QuotaState.IMPOSSIBLE]: { label: "Not possible here", tone: "neutral" },
  [QuotaState.FAILED]: { label: "Failed", tone: "danger" },
};

export const describeQuotas = (s: QuotaState) => states[s] ?? states[QuotaState.UNSPECIFIED];

/** Whether the server waits for a restart to turn its disk limits on or off. */
export const needsRestart = (s: QuotaState) =>
  s === QuotaState.RESTART_TO_TURN_ON || s === QuotaState.RESTART_TO_TURN_OFF;

/** Whether somebody asked for disk limits, whatever became of it. */
export const isWanted = (q: Pick<GetQuotasResponse, "state">) =>
  q.state === QuotaState.ON || q.state === QuotaState.RESTART_TO_TURN_ON;

/** How long a server may be away before it is said that something is wrong. */
export const restartLimit = 10 * 60_000;
