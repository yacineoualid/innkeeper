// SPDX-License-Identifier: AGPL-3.0-only

import { useLocation, useRouter, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

/** What a page opens for whoever chose it in "Find or do" (ADR-0080). */
export type AskedFor =
  | "customer"
  | "bill"
  | "site"
  | "domain"
  | "mail"
  | "never"
  | "question"
  | "order";

/**
 * It goes along with the way to the page, and is in no address: what somebody has typed is not for logs. The
 * browser keeps it with the page until that has opened it.
 */
export interface Asked {
  /** A form, or one thing of a list. */
  open?: AskedFor;
  /** Which one: a domain, or a mailbox by its address. */
  which?: string;
  /** What to do with it: for a domain with mail "new", "list" or "address", for a mailbox "passwords", for an order "take" or "move". */
  part?: string;
  /** What the form begins with. */
  fill?: string;
  /** For which project it is, if the page is not that project's. */
  projectId?: string;
  /** What of the page to bring into view: a card, a form or one of a list, by its title. */
  show?: string;
}

declare module "@tanstack/react-router" {
  interface HistoryState {
    asked?: Asked;
    /** The site that somebody has just made, by its name: its page shows how that goes, also after a reload. */
    justMade?: string;
  }
}

/** Takes it once: whoever comes back to the page, or loads it again, finds it as it is. */
function useTaken() {
  const router = useRouter({ warn: false });
  return (left?: Asked) =>
    void router.navigate({
      to: ".",
      search: true,
      hash: true,
      replace: true,
      // The page stays where it is.
      resetScroll: false,
      state: (was) => ({ ...was, asked: left }),
    });
}

/**
 * Opens something on a page, if somebody came for that. ready says that the page has it by now. Pages that
 * are shown without a router, such as in a test, are never asked.
 */
export function useAsked(what: AskedFor, open: (asked: Asked) => void, ready = true) {
  const asked = useLocation({ select: (l) => l.state.asked });
  const taken = useTaken();
  const run = useRef({ open, taken });
  run.current = { open, taken };
  const mine = ready && asked?.open === what ? asked : undefined;
  useEffect(() => {
    if (!mine) return;
    run.current.open(mine);
    // The frame brings into view what opens now.
    run.current.taken(mine.show ? { show: mine.show } : undefined);
  }, [mine]);
}

const fields = "input:not([type=hidden]):not([type=file]), textarea, select";

/** How long a page may still grow once a part of it is in view, such as by a list above it that arrives. */
const grows = 3_000;

/** Brings a part of the page into view, with the focus in its first field, or on its title. */
export function bring(part: Element) {
  const field =
    part.querySelector<HTMLElement>(fields) ?? part.querySelector<HTMLElement>("h2, h3");
  const come = () => part.scrollIntoView?.({ block: "start", behavior: "instant" });
  come();
  if (field && !field.matches(fields)) field.tabIndex = -1;
  field?.focus({ preventScroll: true });
  if (typeof ResizeObserver === "undefined") return;
  const page = document.getElementById("page") ?? document.body;
  const watch = new ResizeObserver(come);
  watch.observe(page);
  // Until somebody goes on themselves.
  const own = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
  const stop = () => {
    watch.disconnect();
    clearTimeout(over);
    for (const e of own) window.removeEventListener(e, stop);
  };
  const over = setTimeout(stop, grows);
  for (const e of own) window.addEventListener(e, stop, { passive: true });
}

/** A card or a form, by its title. */
export function partNamed(name: string, page: ParentNode = document): Element | undefined {
  for (const e of page.querySelectorAll("#page h2, #page h3")) {
    if (e.textContent?.trim() === name) return e.closest("li, section, form, article") ?? e;
  }
  return [...page.querySelectorAll("#page [aria-label]")].find(
    (e) => e.getAttribute("aria-label") === name,
  );
}

/** How long a page may take until what was asked for is there. */
const patience = 10_000;

/**
 * Brings what somebody came for into view, on whichever page that is. For the frame, once. What has to be opened
 * first, the page opens before, and the router has put the page to its top by then.
 */
export function useShown() {
  const asked = useLocation({ select: (l) => l.state.asked });
  const settled = useRouterState({
    select: (s) => s.status === "idle" && s.resolvedLocation?.href === s.location.href,
  });
  const show = settled && !asked?.open ? asked?.show : undefined;
  const taken = useTaken();
  const done = useRef(taken);
  done.current = taken;
  useEffect(() => {
    if (!show) return;
    const look = () => {
      const part = partNamed(show);
      if (!part) return;
      stop();
      done.current();
      bring(part);
    };
    const watch = new MutationObserver(look);
    const soon = setTimeout(() => {
      watch.observe(document.body, { childList: true, subtree: true });
      look();
    });
    const over = setTimeout(() => stop(), patience);
    const stop = () => {
      watch.disconnect();
      clearTimeout(soon);
      clearTimeout(over);
    };
    return stop;
  }, [show]);
}
