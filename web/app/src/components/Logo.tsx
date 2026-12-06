// SPDX-License-Identifier: AGPL-3.0-only

import logoColor from "../assets/innkeeper-horizontal-color.svg";
import logoOnDark from "../assets/innkeeper-horizontal-on-dark.svg";
import { useTheme } from "../lib/theme.ts";

/**
 * The horizontal logo, in the version made for the current background.
 * Brand rule: at least 120 px wide, so the default height is 36 px.
 */
export function Logo({ className = "h-9 w-auto" }: { className?: string }) {
  const { resolved } = useTheme();
  return (
    <img
      src={resolved === "dark" ? logoOnDark : logoColor}
      alt="Innkeeper"
      width={922}
      height={256}
      className={className}
    />
  );
}
