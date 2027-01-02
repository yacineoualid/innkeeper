// SPDX-License-Identifier: AGPL-3.0-only

import type { User } from "@innkeeper/api";
import { Link, useLocation } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { useShown } from "../lib/asked.ts";
import { MenuHere } from "../lib/menuHere.ts";
import { type NavGroup, openEntry } from "../lib/nav.ts";
import { useFreshNeeds, useNeeds, withWaits } from "../lib/needs.ts";
import { useWide } from "../lib/wide.ts";
import type { Adding } from "../lib/windows.ts";
import { PlaceBesideTabs } from "./BesideTabs.tsx";
import { CancelLink } from "./CancelLink.tsx";
import { ControlPlaneStatus } from "./ControlPlaneStatus.tsx";
import { Find, FindField, useFinder } from "./finder/FindField.tsx";
import { Logo } from "./Logo.tsx";
import { MainMenu, PageTabs, PhoneBar } from "./MainMenu.tsx";
import { NewVersionNotice } from "./NewVersionNotice.tsx";
import { AddWindow } from "./panel/add/AddWindow.tsx";
import { RunsOn } from "./RunsOn.tsx";
import { ThemeToggle } from "./ThemeToggle.tsx";
import { UserMenu } from "./UserMenu.tsx";
import { WithdrawLink } from "./WithdrawLink.tsx";

/**
 * The frame of the console and the panel. Beside the page stands the menu, with where one is and the
 * field "Find or do" above it, and who one is below. On a phone, four entries are in a bar at the bottom, and the rest behind
 * "More".
 */
export function AreaShell({
  area,
  home,
  menu: entries,
  place,
  account,
  above,
  brief = false,
  projectId,
  children,
}: {
  area: string;
  /** The area's own first page. */
  home: string;
  menu: NavGroup[];
  /** Where one is, such as at one of several projects; in short at the top of a phone. */
  place?: (slim: boolean) => ReactNode;
  /** The signed-in user, and the page of their account. */
  account?: { user: User; page: "/console/account" | "/panel/account" };
  /** What stands over the page, whatever is on it. */
  above?: ReactNode;
  /** Says nothing of versions, for those who do not run the server. */
  brief?: boolean;
  /** The project at which somebody looks, for what they can do there. */
  projectId?: string;
  children: ReactNode;
}) {
  const wide = useWide();
  const finder = useFinder();
  const [adding, setAdding] = useState<Adding>();
  const [beside, setBeside] = useState<HTMLElement | null>(null);
  useShown();
  const { data } = useNeeds();
  useFreshNeeds();
  const menu = withWaits(entries, data?.needs);
  const path = useLocation({ select: (l) => l.pathname });
  const { entry, tab } = openEntry(menu, path);
  const logo = (
    <Link
      to={home}
      className="shrink-0 rounded-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    >
      <Logo small={!wide && !!place} />
    </Link>
  );
  const page = (
    <div className="mx-auto flex w-full max-w-6xl flex-1 flex-col gap-6 px-4 py-6 sm:px-8">
      <main id="page" tabIndex={-1} className="min-w-0 flex-1 outline-none">
        <NewVersionNotice />
        {/* A single thing, such as one ticket, has a way back in its place. */}
        {entry?.tabs && tab && (
          <div className="mb-6 flex flex-wrap-reverse items-end justify-between gap-x-6 border-b border-line">
            <div className="max-w-full min-w-0">
              <PageTabs entry={entry} open={tab.to} />
            </div>
            <div ref={setBeside} className="pb-1.5 empty:hidden" />
          </div>
        )}
        <PlaceBesideTabs value={entry?.tabs && tab ? beside : null}>
          <MenuHere value={entries}>{children}</MenuHere>
        </PlaceBesideTabs>
      </main>
      <footer className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-t border-line pt-4">
        <ControlPlaneStatus brief={brief} />
        {brief && (
          <span className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <CancelLink />
            <WithdrawLink />
            <RunsOn />
          </span>
        )}
      </footer>
    </div>
  );
  return (
    <>
      <a
        href="#page"
        className="sr-only z-50 rounded-md bg-primary px-4 py-2 text-sm font-semibold text-on-primary focus:not-sr-only focus:fixed focus:start-3 focus:top-3"
      >
        Go to the page
      </a>
      <Find menu={entries} projectId={projectId} onAdd={setAdding} {...finder} />
      <AddWindow add={adding} onClose={() => setAdding(undefined)} />
      <div className="flex min-h-dvh">
        {wide && (
          <div className="sticky top-0 flex h-dvh w-64 shrink-0 flex-col gap-3 border-e border-line bg-side pt-4 max-lg:hidden">
            <div className="px-5">{logo}</div>
            {place && <div className="px-3">{place(false)}</div>}
            <div className="px-3">
              <FindField onOpen={() => finder.setOpen(true)} />
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-3">
              <MainMenu label={area} groups={menu} open={entry} />
            </div>
            <div className="flex items-center justify-between gap-2 border-t border-line px-3 py-2">
              {account ? <UserMenu user={account.user} accountPage={account.page} /> : <span />}
              <ThemeToggle />
            </div>
          </div>
        )}
        {/* The page stays the same one if the window changes: nobody loses what they have typed. */}
        <div className="flex min-w-0 flex-1 flex-col max-lg:pb-[calc(3.9rem+env(safe-area-inset-bottom))]">
          {above}
          {!wide && (
            <header className="flex items-center gap-2 px-4 pt-3 sm:px-8">
              {logo}
              <div className="flex min-w-0 flex-1">{place?.(true)}</div>
              <FindField slim onOpen={() => finder.setOpen(true)} />
              {account && <UserMenu user={account.user} accountPage={account.page} />}
            </header>
          )}
          {page}
          {!wide && (
            <PhoneBar label={area} groups={menu} open={entry}>
              <div className="mt-4 flex items-center justify-between gap-4 border-t border-line px-3 pt-4 text-sm font-medium">
                Colour theme
                <ThemeToggle />
              </div>
            </PhoneBar>
          )}
        </div>
      </div>
    </>
  );
}
