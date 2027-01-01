// SPDX-License-Identifier: AGPL-3.0-only

import { Menu, MenuLabel, MenuRadioGroup, MenuRadioItem } from "@innkeeper/ui";
import { Monitor, Moon, Sun } from "lucide-react";
import { type FrontLanguage, frontWords } from "../lib/frontWords.ts";
import { setThemePreference, type ThemePreference, useTheme } from "../lib/theme.ts";

const icons: Record<ThemePreference, typeof Sun> = { system: Monitor, light: Sun, dark: Moon };

/** One button that opens the choice of colour theme, to save room on phones. */
export function ThemeToggle({ language = "en" }: { language?: FrontLanguage }) {
  const { preference } = useTheme();
  const w = frontWords[language];
  const Icon = icons[preference];
  return (
    <Menu
      align="end"
      trigger={
        <button
          type="button"
          aria-label={`${w.theme}: ${w.themes[preference]}`}
          title={w.theme}
          className="rounded-full border border-line bg-surface p-2 text-fg-muted transition-colors hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
        >
          <Icon aria-hidden size={16} />
        </button>
      }
    >
      <ThemeChoice language={language} />
    </Menu>
  );
}

/** The choice itself, for a menu that has more in it. */
export function ThemeChoice({ language = "en" }: { language?: FrontLanguage }) {
  const { preference } = useTheme();
  const w = frontWords[language];
  return (
    <>
      <MenuLabel>{w.theme}</MenuLabel>
      <MenuRadioGroup value={preference} onChange={setThemePreference}>
        {(Object.keys(icons) as ThemePreference[]).map((value) => {
          const Icon = icons[value];
          return (
            <MenuRadioItem key={value} value={value}>
              <span className="flex items-center gap-2">
                <Icon aria-hidden size={14} />
                {w.themes[value]}
              </span>
            </MenuRadioItem>
          );
        })}
      </MenuRadioGroup>
    </>
  );
}
