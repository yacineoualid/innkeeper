// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";

/** Records that cannot be taken over, with why. */
export function LeftOut({ lines }: { lines: string[] }) {
  return (
    <Notice tone="warning" title={lines.length === 1 ? "Left out" : `${lines.length} left out`}>
      <ul className="flex flex-col gap-1">
        {lines.map((l) => (
          <li key={l} className="break-words">
            {l}
          </li>
        ))}
      </ul>
    </Notice>
  );
}
