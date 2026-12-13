// SPDX-License-Identifier: AGPL-3.0-only

import { Menu, MenuLabel, MenuRadioGroup, MenuRadioItem } from "@innkeeper/ui";
import { Monitor, Moon, Sun } from "lucide-react";
import { setThemePreference, type ThemePreference, useTheme } from "../lib/theme.ts";

const options: Record<ThemePreference, { label: string; Icon: typeof Sun }> = {
  system: { label: "System", Icon: Monitor },
  light: { label: "Light", Icon: Sun },
  dark: { label: "Dark", Icon: Moon },
};

/** One button that opens the choice of colour theme, to save room on phones. */
export function ThemeToggle() {
  const { preference } = useTheme();
  const { label, Icon } = options[preference];
  return (
    <Menu
      align="end"
      trigger={
        <button
          type="button"
          aria-label={`Colour theme: ${label}`}
          title="Colour theme"
          className="rounded-full border border-line bg-surface p-2 text-fg-muted transition-colors hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
        >
          <Icon aria-hidden size={16} />
        </button>
      }
    >
      <MenuLabel>Colour theme</MenuLabel>
      <MenuRadioGroup value={preference} onChange={setThemePreference}>
        {(Object.keys(options) as ThemePreference[]).map((value) => {
          const option = options[value];
          return (
            <MenuRadioItem key={value} value={value}>
              <span className="flex items-center gap-2">
                <option.Icon aria-hidden size={14} />
                {option.label}
              </span>
            </MenuRadioItem>
          );
        })}
      </MenuRadioGroup>
    </Menu>
  );
}
