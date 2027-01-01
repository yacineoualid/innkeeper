// SPDX-License-Identifier: Apache-2.0

import { useMemo } from "react";
import { qrCode } from "./qr.ts";

/**
 * A code for the camera of a phone, dark on white in both themes, as cameras want it. Whoever has the phone in hand
 * already cannot point it at itself: give the address as a link beside it.
 */
export function QrCode({
  value,
  label,
  size = 148,
}: {
  /** What the phone opens, such as an address. */
  value: string;
  /** What it is, for those who do not see it. */
  label: string;
  size?: number;
}) {
  const { path, edge } = useMemo(() => {
    const grid = qrCode(value);
    const runs: string[] = [];
    grid.forEach((row, y) => {
      for (let x = 0; x < row.length; x++) {
        if (!row[x]) continue;
        const from = x;
        while (row[x + 1]) x++;
        const n = x - from + 1;
        runs.push(`M${from} ${y}h${n}v1h-${n}z`);
      }
    });
    return { path: runs.join(""), edge: grid.length + 8 };
  }, [value]);
  return (
    <svg
      role="img"
      aria-label={label}
      // Four squares of white around it are part of the code.
      viewBox={`-4 -4 ${edge} ${edge}`}
      width={size}
      height={size}
      shapeRendering="crispEdges"
      className="shrink-0 rounded-lg"
    >
      <rect x={-4} y={-4} width={edge} height={edge} fill="white" />
      <path d={path} fill="black" />
    </svg>
  );
}
