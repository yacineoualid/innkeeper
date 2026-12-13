// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { ControlPlaneStatus } from "./ControlPlaneStatus.tsx";
import { Logo } from "./Logo.tsx";
import { ThemeToggle } from "./ThemeToggle.tsx";

export interface NavItem {
  label: string;
  /** Route path; items without one are planned and shown as disabled. */
  to?: string;
  /** For planned items: the milestone that delivers them. */
  milestone?: string;
}

/** Page frame shared by the Admin console, Customer panel and storefront. */
export function AreaShell({
  area,
  nav,
  account,
  children,
}: {
  area: string;
  nav: NavItem[];
  /** The signed-in user's menu, if any. */
  account?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="border-b border-line bg-surface">
        {/*
          Below md the header is compact: the area name is kept for screen
          readers only, and the account controls show icons. flex-wrap is a
          last resort for screens narrower than about 350 px.
        */}
        <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-6">
          <Link to="/" className="shrink-0 rounded-md">
            <Logo />
          </Link>
          <span className="sr-only md:not-sr-only md:whitespace-nowrap md:rounded-full md:bg-canvas md:px-2.5 md:py-0.5 md:text-xs md:font-medium md:text-fg-muted">
            {area}
          </span>
          <div className="ml-auto flex items-center gap-2 md:gap-3">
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
                    activeOptions={{ exact: true }}
                    className="block whitespace-nowrap rounded-md px-3 py-2 text-sm font-medium text-fg-muted hover:bg-surface hover:text-fg data-[status=active]:bg-primary data-[status=active]:text-on-primary"
                  >
                    {item.label}
                  </Link>
                ) : (
                  <span
                    aria-disabled="true"
                    className="flex items-center justify-between gap-2 whitespace-nowrap rounded-md px-3 py-2 text-sm text-fg-muted"
                  >
                    {item.label}
                    {item.milestone && (
                      <span className="rounded bg-accent px-1.5 font-mono text-[0.6875rem] font-medium text-on-accent">
                        {item.milestone}
                      </span>
                    )}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </nav>
        <main className="min-w-0 flex-1">{children}</main>
      </div>

      <footer className="border-t border-line">
        <div className="mx-auto max-w-7xl px-4 py-3 sm:px-6">
          <ControlPlaneStatus />
        </div>
      </footer>
    </div>
  );
}

/** Card with a title, used for page sections. */
export function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-xl border border-line bg-surface p-5 shadow-xs">
      <h2 className="text-base font-semibold">{title}</h2>
      <div className="mt-3 text-sm">{children}</div>
    </section>
  );
}
