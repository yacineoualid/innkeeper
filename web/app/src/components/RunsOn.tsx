// SPDX-License-Identifier: AGPL-3.0-only

import { useFace } from "../lib/brand.ts";

const source = "https://github.com/yacineoualid/innkeeper";

/**
 * Says what runs the pages, with the way to its source code. A host can turn it off (ADR-0067,
 * decision 17).
 */
export function RunsOn({ before = "Runs on" }: { before?: string }) {
  const face = useFace();
  if (!face?.saysInnkeeper) return null;
  return (
    <span className="text-sm text-fg-muted">
      {before}{" "}
      <a href={source} rel="noreferrer" className="underline underline-offset-4 hover:text-fg">
        Innkeeper
      </a>
    </span>
  );
}
