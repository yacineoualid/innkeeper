// SPDX-License-Identifier: AGPL-3.0-only

import type { Role } from "@innkeeper/tokens";

/** The most one input call carries, as the control plane accepts it. */
export const maxInputBytes = 64 * 1024;

/**
 * A queue for what is typed into a terminal: it sends in order, one call at
 * a time, and what is typed while a call is on its way goes in the next
 * one. Nothing is sent before start, when the terminal's session is known.
 */
export function inputQueue(
  send: (data: Uint8Array) => Promise<unknown>,
  onError: (e: unknown) => void,
) {
  let pending: Uint8Array[] = [];
  let busy = false;
  let ready = false;
  let failed = false;

  async function flush() {
    if (busy || !ready || failed || pending.length === 0) return;
    busy = true;
    try {
      while (pending.length > 0) {
        const chunk = concat(pending);
        pending = [];
        for (let i = 0; i < chunk.length; i += maxInputBytes) {
          await send(chunk.subarray(i, i + maxInputBytes));
        }
      }
    } catch (e) {
      failed = true;
      onError(e);
    } finally {
      busy = false;
    }
  }

  return {
    push(data: Uint8Array) {
      if (data.length === 0) return;
      pending.push(data);
      void flush();
    },
    start() {
      ready = true;
      void flush();
    },
  };
}

function concat(parts: Uint8Array[]): Uint8Array {
  if (parts.length === 1 && parts[0]) return parts[0];
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

/**
 * The terminal's colours, from the theme's semantic roles. They are read
 * from the page's --ik- variables (tokens.css): Tailwind's --color- names
 * exist only where its own classes use them.
 */
export function terminalTheme(style: Pick<CSSStyleDeclaration, "getPropertyValue">) {
  const role = (name: Role) => style.getPropertyValue(`--ik-${name}`).trim() || undefined;
  return {
    background: role("raised"),
    foreground: role("fg"),
    cursor: role("primary"),
    cursorAccent: role("raised"),
    selectionBackground: role("info-soft"),
  };
}
