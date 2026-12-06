// SPDX-License-Identifier: AGPL-3.0-only

import { Monitor, Moon, Sun } from "lucide-react";
import { setThemePreference, type ThemePreference, useTheme } from "../lib/theme.ts";

const options: { value: ThemePreference; label: string; Icon: typeof Sun }[] = [
  { value: "system", label: "Use the system theme", Icon: Monitor },
  { value: "light", label: "Light theme", Icon: Sun },
  { value: "dark", label: "Dark theme", Icon: Moon },
];

export function ThemeToggle() {
  const { preference } = useTheme();
  return (
    <fieldset className="inline-flex rounded-full border border-line bg-surface p-0.5">
      <legend className="sr-only">Colour theme</legend>
      {options.map(({ value, label, Icon }) => (
        <button
          key={value}
          type="button"
          aria-label={label}
          aria-pressed={preference === value}
          title={label}
          onClick={() => setThemePreference(value)}
          className="rounded-full p-1.5 text-fg-muted transition-colors hover:text-fg aria-pressed:bg-canvas aria-pressed:text-fg"
        >
          <Icon aria-hidden size={16} />
        </button>
      ))}
    </fieldset>
  );
}
