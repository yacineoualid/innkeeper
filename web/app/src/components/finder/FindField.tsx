// SPDX-License-Identifier: AGPL-3.0-only

import { Finder, FinderField } from "@innkeeper/ui";
import { Search } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { NavGroup } from "../../lib/nav.ts";
import type { Adding } from "../../lib/windows.ts";

// It has a list of all that people do here, which nobody needs before they open it.
let here: typeof import("./FindOrDo.tsx") | undefined;
const program = async () => {
  here ??= await import("./FindOrDo.tsx");
  return here;
};

const mac = /Mac|iPhone|iPad/.test(globalThis.navigator?.platform ?? "");
export const shortcut = mac ? "⌘ K" : "Ctrl K";

/** Whether a key is meant for something that has keys of its own: a terminal, an editor, or a dialog. */
function elsewhere(e: KeyboardEvent): boolean {
  const at = e.target instanceof Element ? e.target : undefined;
  return (
    !!at?.closest(".xterm, .cm-editor") ||
    // What is open at the side of a list is only being looked at.
    !!document.querySelector("[role=dialog]:not([data-aside]), [role=menu]")
  );
}

/** Whether "Find or do" is open. Ctrl K opens it from anywhere, or ⌘ K on a Mac. */
export function useFinder() {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const press = (e: KeyboardEvent) => {
      const asked = e.key.toLowerCase() === "k" && (mac ? e.metaKey : e.ctrlKey);
      if (!asked || e.altKey || e.shiftKey || elsewhere(e)) return;
      e.preventDefault();
      setOpen(true);
    };
    window.addEventListener("keydown", press);
    return () => window.removeEventListener("keydown", press);
  }, []);
  // Once the page has settled, it is fetched: then it is there with the first letter.
  useEffect(() => {
    const soon = setTimeout(() => void program(), 3_000);
    return () => clearTimeout(soon);
  }, []);
  return { open, setOpen };
}

/** The field in the menu, or on a phone the magnifier at the top. */
export function FindField({ slim = false, onOpen }: { slim?: boolean; onOpen: () => void }) {
  if (!slim) {
    return (
      <FinderField
        label="Find or do"
        shortcut={shortcut}
        onOpen={onOpen}
        onNear={() => void program()}
      />
    );
  }
  return (
    <button
      type="button"
      aria-label="Find or do"
      aria-haspopup="dialog"
      onClick={onOpen}
      onPointerDown={() => void program()}
      className="grid size-11 shrink-0 place-items-center rounded-md hover:bg-track focus-visible:outline-2 focus-visible:outline-focus"
    >
      <Search aria-hidden size={22} />
    </button>
  );
}

/**
 * What opens. The field itself is there at once, with the keyboard of a phone, and takes what somebody types until
 * the rest is there.
 */
export function Find({
  menu,
  projectId,
  onAdd,
  open,
  setOpen,
}: {
  menu: NavGroup[];
  /** The project at which somebody looks. */
  projectId?: string;
  /** Opens a small window over the page. */
  onAdd: (add: Adding) => void;
  open: boolean;
  setOpen: (open: boolean) => void;
}) {
  const [typed, setTyped] = useState("");
  const [loaded, setLoaded] = useState(here);
  const early = useRef("");
  useEffect(() => {
    if (open && !loaded) void program().then(setLoaded);
  }, [open, loaded]);
  const rest = loaded ?? here;
  if (rest) {
    return (
      <rest.FindOrDo
        menu={menu}
        projectId={projectId}
        onAdd={onAdd}
        open={open}
        setOpen={setOpen}
        typed={typed}
        setTyped={setTyped}
        early={early}
      />
    );
  }
  return (
    <Finder
      open={open}
      onOpenChange={setOpen}
      title="What do you want to find or do?"
      placeholder="Find something, or do it"
      words={typed}
      onWords={setTyped}
      groups={[]}
      busy
      early={early}
      said=""
      onChoose={() => {}}
    />
  );
}
