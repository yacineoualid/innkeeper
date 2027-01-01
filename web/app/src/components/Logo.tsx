// SPDX-License-Identifier: AGPL-3.0-only

import { Door } from "@innkeeper/ui";
import logoColor from "../assets/innkeeper-horizontal-color.svg";
import logoOnDark from "../assets/innkeeper-horizontal-on-dark.svg";
import symbolColor from "../assets/innkeeper-symbol-color.svg";
import symbolOnDark from "../assets/innkeeper-symbol-on-dark.svg";
import { useFace } from "../lib/brand.ts";
import { useTheme } from "../lib/theme.ts";

/**
 * The logo of whoever's page it is, in the version made for the current ground: that of the brand, or
 * its name if it has none, and otherwise our own, which has a rule: at least 120 px wide, so the
 * default height is 36 px. Where there is little room, a small one stands for it: our symbol, or a door
 * with the first letters of a name.
 */
export function Logo({
  className = "h-9 w-auto",
  small = false,
}: {
  className?: string;
  small?: boolean;
}) {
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
          className={`${small ? "h-7 max-w-[30vw]" : "h-9 max-w-[min(15rem,60vw)]"} w-auto object-contain object-left`}
        />
      );
    }
    if (face.name && small) {
      return (
        <span className="block">
          <Door name={face.name} size="sm" />
          <span className="sr-only">{face.name}</span>
        </span>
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
  if (small) {
    return (
      <img
        src={resolved === "dark" ? symbolOnDark : symbolColor}
        alt="Innkeeper"
        width={256}
        height={256}
        className="size-9"
      />
    );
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

/** The door in front of which somebody stands who wants to come in: that of the brand, or our symbol. It is decoration. */
export function BigMark() {
  const { resolved } = useTheme();
  const face = useFace();
  const letter = [...(face?.name ?? "")][0];
  if (letter) return <Door name={letter} size="xl" />;
  return (
    <img
      src={resolved === "dark" ? symbolOnDark : symbolColor}
      alt=""
      width={256}
      height={256}
      className="size-20"
    />
  );
}
