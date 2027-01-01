// SPDX-License-Identifier: AGPL-3.0-only

import { useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

const heading = () => document.querySelector<HTMLElement>("main h1");

/** The title of a page, for the tab of a browser and for whoever hears it: what is on it, where, and whose it is. */
export function titleOf(
  page: string,
  { part, place, whose }: { part?: string; place?: string; whose: string },
): string {
  const on = part && part !== page ? `${page}: ${part}` : page;
  return [on, place === page ? undefined : place, whose].filter(Boolean).join(" – ");
}

const words = (e: Element | null) => e?.textContent?.replace(/\s+/g, " ").trim() || undefined;

/**
 * Names each page after its heading, as a page that is loaded anew would be. Whoever goes to another one is
 * taken to its heading: that is read out, and the next Tab goes on from there. Who has gone into a field or a
 * window meanwhile stays there.
 */
export function useToldPages(whose: string) {
  // That of the page that is there, and not yet that of one which is being loaded.
  const path = useRouterState({ select: (s) => s.resolvedLocation?.pathname });
  const was = useRef(path);
  const goes = useRef(false);
  const look = useRef(() => {});
  useEffect(() => {
    if (was.current === path) return;
    // The first page is there by itself, and the browser reads it out.
    goes.current = was.current !== undefined;
    was.current = path;
    look.current();
  }, [path]);
  useEffect(() => {
    let before = "";
    let waits = 0;
    const tell = () => {
      waits = 0;
      const h = heading();
      const says = words(h);
      if (!h || !says) return;
      const place = document.querySelector<HTMLElement>("[data-place]")?.dataset.place;
      // A thing with several parts, such as a server, has the open one among its tabs.
      const part = words(document.querySelector("main nav [aria-current=page]"));
      const title = titleOf(says, { part, place, whose });
      if (title !== before) {
        before = title;
        document.title = title;
      }
      if (!goes.current) return;
      goes.current = false;
      const at = document.activeElement;
      const busy = at?.closest("main, [role=dialog]") && at !== document.getElementById("page");
      if (busy) return;
      if (!h.hasAttribute("tabindex")) h.tabIndex = -1;
      h.style.outline = "none"; // it is no control, and the page shows where one is
      h.focus({ preventScroll: true });
    };
    const soon = () => {
      waits ||= requestAnimationFrame(tell);
    };
    look.current = soon;
    tell();
    const eyes = new MutationObserver(soon);
    eyes.observe(document.body, { childList: true, subtree: true, characterData: true });
    return () => {
      eyes.disconnect();
      cancelAnimationFrame(waits);
    };
  }, [whose]);
}
