// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import type { ReactNode } from "react";

/** Says that a page is a prototype on made-up data (ADR-0016). */
export function PrototypeNotice({ children }: { children: ReactNode }) {
  return (
    <Notice tone="info" title="Prototype with sample data">
      {children}
    </Notice>
  );
}
