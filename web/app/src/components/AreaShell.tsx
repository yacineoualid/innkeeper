// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { CancelLink } from "./CancelLink.tsx";
import { ControlPlaneStatus } from "./ControlPlaneStatus.tsx";
import { Logo } from "./Logo.tsx";
import { NewVersionNotice } from "./NewVersionNotice.tsx";
import { RunsOn } from "./RunsOn.tsx";
import { ThemeToggle } from "./ThemeToggle.tsx";
import { WithdrawLink } from "./WithdrawLink.tsx";

export interface NavItem {
  label: string;
  /** Route path; items without one are planned and shown as disabled. */
  to?: string;
  /** Its page has sections with addresses of their own, which are the same item. */
  sections?: boolean;
  /** How many things wait there. */
  waits?: number;
  /** For planned items: the milestone that delivers them. */
  milestone?: string;
}

/** Page frame shared by the Admin console, Customer panel and storefront. */
export function AreaShell({
  area,
  nav,
  account,
  brief = false,
  children,
}: {
  area: string;
  nav: NavItem[];
  /** The signed-in user's menu, if any. */
  account?: ReactNode;
  /** Says nothing of versions, for those who do not run the server. */
  brief?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex max-w-7xl items-center gap-4 px-4 py-3 sm:px-6">
          {/* The area's own first page, as the rest of the frame is its too. */}
          <Link to={nav.find((item) => item.to)?.to ?? "/"} className="shrink-0 rounded-md">
            <Logo />
          </Link>
          <span className="hidden rounded-full bg-track px-2.5 py-0.5 text-xs font-medium whitespace-nowrap text-fg-muted min-[28rem]:inline">
            {area}
          </span>
          <div className="ms-auto flex items-center gap-3">
            <ThemeToggle />
            {account}
          </div>
        </div>
      </header>

      <div className="mx-auto flex w-full max-w-7xl flex-1 flex-col gap-6 px-4 py-6 sm:px-6 md:flex-row">
        <nav aria-label={area} className="md:w-56 md:shrink-0">
          <ul className="flex gap-1 overflow-x-auto md:flex-col">
            {nav.map((item) => (
              <li key={item.label}>
                {item.to ? (
                  <Link
                    to={item.to}
                    activeOptions={{ exact: !item.sections }}
                    className="flex items-center justify-between gap-2 whitespace-nowrap rounded-md px-3 py-2 text-sm font-medium text-fg-muted hover:bg-track hover:text-fg data-[status=active]:bg-open data-[status=active]:font-semibold data-[status=active]:text-fg"
                  >
                    {item.label}
                    {!!item.waits && (
                      <span className="relative grid min-w-5.5 place-items-center rounded-full bg-lamp px-1.5 text-xs font-semibold tabular-nums text-on-lamp">
                        {item.waits}
                        <span className="sr-only"> waiting</span>
                      </span>
                    )}
                  </Link>
                ) : (
                  <span
                    aria-disabled="true"
                    className="flex items-center justify-between gap-2 whitespace-nowrap rounded-md px-3 py-2 text-sm text-fg-muted"
                  >
                    {item.label}
                    {item.milestone && (
                      <span className="rounded bg-track px-1.5 text-[0.6875rem] font-medium text-fg">
                        Later
                      </span>
                    )}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </nav>
        <main className="min-w-0 flex-1">
          <NewVersionNotice />
          {children}
        </main>
      </div>

      <footer className="border-t border-line">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-x-6 gap-y-2 px-4 py-3 sm:px-6">
          <ControlPlaneStatus brief={brief} />
          {brief && (
            <span className="flex flex-wrap items-center gap-x-6 gap-y-2">
              <CancelLink />
              <WithdrawLink />
              <RunsOn />
            </span>
          )}
        </div>
      </footer>
    </div>
  );
}
