// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";

export type ThemePreference = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

/** localStorage key; public/theme-init.js reads it before the first paint. */
export const THEME_STORAGE_KEY = "ik-theme";

const DARK_QUERY = "(prefers-color-scheme: dark)";
const listeners = new Set<() => void>();

function readPreference(): ThemePreference {
  try {
    const value = localStorage.getItem(THEME_STORAGE_KEY);
    if (value === "light" || value === "dark") return value;
  } catch {
    // Storage can be unavailable (private mode, blocked cookies).
  }
  return "system";
}

let preference: ThemePreference = readPreference();

function systemPrefersDark(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia(DARK_QUERY).matches;
}

/** Saves the preference and applies it to <html data-theme>. */
export function setThemePreference(next: ThemePreference): void {
  preference = next;
  try {
    if (next === "system") localStorage.removeItem(THEME_STORAGE_KEY);
    else localStorage.setItem(THEME_STORAGE_KEY, next);
  } catch {
    // Not saved, but still applied for this page.
  }
  if (next === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = next;
  for (const notify of listeners) notify();
}

function subscribe(notify: () => void): () => void {
  listeners.add(notify);
  const media = typeof window.matchMedia === "function" ? window.matchMedia(DARK_QUERY) : null;
  media?.addEventListener("change", notify);
  return () => {
    listeners.delete(notify);
    media?.removeEventListener("change", notify);
  };
}

function snapshot(): string {
  return `${preference}:${systemPrefersDark() ? "dark" : "light"}`;
}

/** The user's theme preference and the theme actually shown. */
export function useTheme(): { preference: ThemePreference; resolved: ResolvedTheme } {
  const [pref, system] = useSyncExternalStore(subscribe, snapshot, () => "system:light").split(
    ":",
  ) as [ThemePreference, ResolvedTheme];
  return { preference: pref, resolved: pref === "system" ? system : pref };
}
