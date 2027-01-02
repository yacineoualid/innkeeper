// SPDX-License-Identifier: AGPL-3.0-only

import { Sheet } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Ellipsis } from "lucide-react";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { barEntries, type NavEntry, type NavGroup } from "../lib/nav.ts";
import { SectionRow, sectionClasses } from "./SectionRow.tsx";

/**
 * How many things wait there: the lamp of an entry. In a link, it has an ID and describes the link, whose
 * name stays the same.
 */
export function Waits({
  count,
  what = "waiting",
  id,
}: {
  count?: number;
  what?: string;
  id?: string;
}) {
  if (!count) return null;
  return (
    <>
      <span
        aria-hidden
        className="grid h-5.5 min-w-5.5 shrink-0 place-items-center rounded-full bg-lamp px-1.5 text-xs font-semibold tabular-nums text-on-lamp"
      >
        {count}
      </span>
      {id ? (
        <span id={id} hidden>
          {count} {what}
        </span>
      ) : (
        <span className="sr-only">
          {count} {what}
        </span>
      )}
    </>
  );
}

const exactly = { exact: true, includeSearch: false } as const;

/** A group, and not a list of that name: the page of the servers has a list called "Servers". */
function Group({ id, label, children }: { id: string; label?: string; children: ReactNode }) {
  if (!label) return <div>{children}</div>;
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset is for a form
    <div role="group" aria-labelledby={id}>
      <p id={id} className="px-3 pb-0.5 text-xs font-medium text-fg-muted">
        {label}
      </p>
      {children}
    </div>
  );
}

/** The menu: entries with their icons, in groups. */
export function MainMenu({
  label,
  groups,
  open,
  onChosen,
}: {
  label: string;
  groups: NavGroup[];
  /** The entry to which the page belongs. */
  open?: NavEntry;
  /** Somebody went somewhere. */
  onChosen?: () => void;
}) {
  const nav = useRef<HTMLElement>(null);
  const id = useId();
  // In a low window, the open one may be out of sight.
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each entry
  useEffect(() => {
    nav.current?.querySelector("[aria-current]")?.scrollIntoView({ block: "nearest" });
  }, [open?.to]);
  return (
    <nav ref={nav} aria-label={label} className="flex flex-col gap-3">
      {groups.map((g, i) => (
        <Group key={g.label ?? i} id={`menu-${i}`} label={g.label}>
          <ul className="flex flex-col">
            {g.entries.map((e) => {
              const here = e.to === open?.to;
              return (
                <li key={e.to}>
                  <Link
                    to={e.to}
                    activeOptions={exactly}
                    aria-current={here ? "page" : undefined}
                    aria-describedby={e.waits ? `${id}-${e.to}` : undefined}
                    onClick={onChosen}
                    className={`flex min-h-9 items-center gap-3 rounded-md px-3 py-1.5 text-sm text-fg hover:bg-track focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus pointer-coarse:min-h-11 ${
                      here ? "bg-open font-semibold" : "font-medium"
                    }`}
                  >
                    <e.icon
                      aria-hidden
                      size={18}
                      className={`shrink-0 ${here ? "text-primary-fg" : "text-fg-muted"}`}
                    />
                    <span className="min-w-0 flex-1">{e.label}</span>
                    <Waits count={e.waits} id={`${id}-${e.to}`} />
                  </Link>
                </li>
              );
            })}
          </ul>
        </Group>
      ))}
    </nav>
  );
}

/** The pages that belong together, above the one that is open. */
export function PageTabs({ entry, open }: { entry: NavEntry; open?: string }) {
  if (!entry.tabs) return null;
  return (
    <SectionRow bare label={`Sections of ${entry.label}`} current={open}>
      {entry.tabs.map((t) => (
        <li key={t.to}>
          <Link
            to={t.to}
            activeOptions={exactly}
            aria-current={t.to === open ? "page" : undefined}
            className={sectionClasses(t.to === open)}
          >
            {t.label}
          </Link>
        </li>
      ))}
    </SectionRow>
  );
}

const barItem =
  "relative flex min-h-13 w-full flex-col items-center justify-center gap-0.5 rounded-md px-1 text-center text-xs focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus";

/** The bar at the bottom of a phone: four entries, and the rest in a sheet. */
export function PhoneBar({
  label,
  groups,
  open,
  children,
}: {
  label: string;
  groups: NavGroup[];
  open?: NavEntry;
  /** What else is in the sheet, under the menu. */
  children?: ReactNode;
}) {
  const [sheet, setSheet] = useState(false);
  const id = useId();
  const entries = barEntries(groups);
  const elsewhere = open && !entries.some((e) => e.to === open.to);
  // What waits behind "More" is said there.
  const waits = groups
    .flatMap((g) => g.entries)
    .filter((e) => !entries.includes(e))
    .reduce((sum, e) => sum + (e.waits ?? 0), 0);
  return (
    <div className="fixed inset-x-0 bottom-0 z-30 border-t border-line bg-surface pb-[env(safe-area-inset-bottom)]">
      <nav aria-label={`${label}, in short`}>
        <ul className="mx-auto flex max-w-xl px-1 py-1">
          {entries.map((e) => {
            const here = e.to === open?.to;
            return (
              <li key={e.to} className="min-w-0 flex-1">
                <Link
                  to={e.to}
                  activeOptions={exactly}
                  aria-current={here ? "page" : undefined}
                  aria-describedby={e.waits ? `${id}-${e.to}` : undefined}
                  className={`${barItem} ${here ? "font-semibold text-primary-fg" : "font-medium text-fg-muted"}`}
                >
                  <e.icon aria-hidden size={22} />
                  <span className="w-full truncate">{e.label}</span>
                  <span className="absolute top-0 left-1/2 ms-1.5">
                    <Waits count={e.waits} id={`${id}-${e.to}`} />
                  </span>
                </Link>
              </li>
            );
          })}
          <li className="min-w-0 flex-1">
            <Sheet
              title={label}
              open={sheet}
              onOpenChange={setSheet}
              trigger={
                <button
                  type="button"
                  aria-describedby={waits ? `${id}-more` : undefined}
                  className={`${barItem} ${elsewhere ? "font-semibold text-primary-fg" : "font-medium text-fg-muted"}`}
                >
                  <Ellipsis aria-hidden size={22} />
                  More
                  <span className="absolute top-0 left-1/2 ms-1.5">
                    <Waits count={waits} id={`${id}-more`} />
                  </span>
                </button>
              }
            >
              <MainMenu
                label={label}
                groups={groups}
                open={open}
                onChosen={() => setSheet(false)}
              />
              {children}
            </Sheet>
          </li>
        </ul>
      </nav>
    </div>
  );
}
