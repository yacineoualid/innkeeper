// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from "react";
import logoColor from "../assets/innkeeper-horizontal-color.svg";
import logoOnDark from "../assets/innkeeper-horizontal-on-dark.svg";
import { useFace } from "../lib/brand.ts";
import { useTheme } from "../lib/theme.ts";

/** The logo of a brand where otherwise its name stands, for pages that are the host's alone. */
export function HostName({ children }: { children?: ReactNode }) {
  const face = useFace();
  return face?.logo || face?.logoDark ? <Logo /> : children;
}

/**
 * The logo of whoever's page it is, in the version made for the current ground: that of the brand, or
 * its name if it has none, and otherwise our own, which has a rule: at least 120 px wide, so the
 * default height is 36 px.
 */
export function Logo({ className = "h-9 w-auto" }: { className?: string }) {
  const { resolved } = useTheme();
  const face = useFace();
  if (face) {
    const logo = (resolved === "dark" && face.logoDark) || face.logo || face.logoDark;
    if (logo) {
      return (
        <img
          src={logo.url}
          alt={face.name || "Start"}
          width={logo.width}
          height={logo.height}
          className="h-9 w-auto max-w-[min(15rem,60vw)] object-contain object-left"
        />
      );
    }
    if (face.name) {
      return (
        <span className="block max-w-[min(18rem,60vw)] truncate py-1 text-lg font-semibold leading-7 tracking-tight text-fg">
          {face.name}
        </span>
      );
    }
  }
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
