// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";

/**
 * Something that is paper for whoever gets it, such as a bill. It is white in the dark, too: one sees what they
 * see. All roles of colour in it are those of the light theme.
 */
export function PaperSheet({ label, children }: { label: string; children: ReactNode }) {
  return (
    <article
      aria-label={label}
      data-paper
      className="@container rounded-sm border border-line bg-surface text-sm text-fg shadow-lg"
    >
      <div className="flex flex-col gap-6 px-5 py-6 @min-[34rem]:px-10 @min-[34rem]:py-9">
        {children}
      </div>
    </article>
  );
}
