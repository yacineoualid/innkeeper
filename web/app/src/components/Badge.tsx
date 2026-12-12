// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from "react";
import type { Tone } from "../lib/tone.ts";

const styles: Record<Tone, string> = {
  neutral: "border-line-strong bg-canvas text-fg-muted",
  info: "border-info bg-info-soft text-info-fg",
  success: "border-success bg-success-soft text-success-fg",
  warning: "border-warning bg-warning-soft text-warning-fg",
  danger: "border-danger bg-danger-soft text-danger-fg",
};

/** A short status label. */
export function Badge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={`rounded-full border px-2 py-0.5 text-xs font-medium ${styles[tone]}`}>
      {children}
    </span>
  );
}
