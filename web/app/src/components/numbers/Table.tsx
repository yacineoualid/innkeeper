// SPDX-License-Identifier: AGPL-3.0-only

import { Button } from "@innkeeper/ui";
import type { ReactNode } from "react";
import { csvOf } from "../../lib/numbers.ts";
import { saveFile } from "../../lib/saveFile.ts";

/** A table whose first column has names, and whose others have numbers. */
export function Table({
  name,
  heads,
  unseen,
  children,
}: {
  name: string;
  heads: string[];
  /** What a head without words is about, for whoever hears the page. */
  unseen?: string;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={`${name}, table`}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a part that scrolls must be reachable by keyboard
      tabIndex={0}
      className="overflow-x-auto"
    >
      <table aria-label={name} className="w-full text-sm">
        <thead>
          <tr className="border-line border-b text-fg-muted">
            {heads.map((h, i) => (
              <th
                key={h}
                scope="col"
                className={`py-2 pe-4 font-medium whitespace-nowrap last:pe-0 ${i > 0 ? "text-end" : "text-start"}`}
              >
                {h || <span className="sr-only">{unseen}</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </section>
  );
}

export function Head({ children }: { children: ReactNode }) {
  return (
    <th scope="row" className="min-w-32 py-2 pe-4 text-start font-normal">
      {children}
    </th>
  );
}

export function Cell({ children }: { children: ReactNode }) {
  return (
    <td className="whitespace-nowrap py-2 pe-4 text-end tabular-nums last:pe-0">{children}</td>
  );
}

/** One number with what it is. */
export function Fact({
  name,
  big,
  children,
}: {
  name: string;
  big?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-fg-muted text-sm">{name}</dt>
      <dd className={`font-semibold tabular-nums ${big ? "text-3xl" : "text-xl"}`}>{children}</dd>
    </div>
  );
}

/** Saves the months for a spreadsheet. */
export function SaveTable({ name, rows }: { name: string; rows: () => string[][] }) {
  return (
    <Button onClick={() => saveFile(name, "text/csv", [csvOf(rows())])}>Save as a table</Button>
  );
}
