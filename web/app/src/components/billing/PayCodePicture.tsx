// SPDX-License-Identifier: AGPL-3.0-only

import type { PayCode } from "@innkeeper/api";

/** The dark modules of a code as one path, row by row. */
export function codePath({ size, dark }: Pick<PayCode, "size" | "dark">): string {
  const isDark = (i: number) => (((dark[i >> 3] ?? 0) >> (7 - (i % 8))) & 1) === 1;
  let path = "";
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const from = x;
      while (x < size && isDark(y * size + x)) x++;
      if (x > from) path += `M${from} ${y}h${x - from}v1h${from - x}z`;
    }
  }
  return path;
}

/** The code with which a banking app fills in a transfer: dark on light in both themes, as
 * cameras want it, with a border of four modules. */
export function PayCodePicture({
  code,
  label = "Code for your banking app",
}: {
  code: PayCode;
  label?: string;
}) {
  const all = code.size + 8;
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`-4 -4 ${all} ${all}`}
      shapeRendering="crispEdges"
      className="w-48 max-w-full rounded-md"
    >
      <rect x={-4} y={-4} width={all} height={all} fill="white" />
      <path d={codePath(code)} fill="black" />
    </svg>
  );
}
