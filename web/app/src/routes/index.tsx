// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowRight, LayoutDashboard, ShoppingCart, UserRound } from "lucide-react";
import { ControlPlaneStatus } from "../components/ControlPlaneStatus.tsx";
import { Logo } from "../components/Logo.tsx";
import { ThemeToggle } from "../components/ThemeToggle.tsx";

export const Route = createFileRoute("/")({ component: Home });

const areas = [
  {
    to: "/console",
    title: "Admin console",
    text: "Servers, hosting accounts, billing and support, for administrators and staff.",
    Icon: LayoutDashboard,
  },
  {
    to: "/panel",
    title: "Customer panel",
    text: "Sites, email, domains, invoices and tickets, in one place for each customer.",
    Icon: UserRound,
  },
  {
    to: "/store",
    title: "Storefront",
    text: "Plans, domain search and checkout for new customers.",
    Icon: ShoppingCart,
  },
] as const;

// Development start page. In a real installation "/" becomes the storefront
// or the sign-in page, depending on the setup wizard's choices.
function Home() {
  return (
    <div className="mx-auto flex min-h-dvh max-w-5xl flex-col px-6 py-8">
      <header className="flex items-center justify-between">
        <Logo />
        <ThemeToggle />
      </header>

      <main className="flex flex-1 flex-col justify-center py-16">
        <h1 className="max-w-2xl text-4xl font-bold tracking-tight text-balance sm:text-5xl">
          Server administration, hosting panel and billing in one platform.
        </h1>
        <p className="mt-4 max-w-2xl text-lg text-fg-muted text-pretty">
          Innkeeper is open source. This is an early development build: pick an area to see where
          its screens will live.
        </p>

        <ul className="mt-10 grid gap-4 sm:grid-cols-3">
          {areas.map(({ to, title, text, Icon }) => (
            <li key={to}>
              <Link
                to={to}
                className="group flex h-full flex-col rounded-xl border border-line bg-surface p-5 shadow-xs transition hover:border-primary hover:shadow-md"
              >
                <Icon aria-hidden className="text-primary-fg" size={24} />
                <span className="mt-4 flex items-center gap-1 font-semibold">
                  {title}
                  <ArrowRight
                    aria-hidden
                    size={16}
                    className="transition-transform group-hover:translate-x-0.5"
                  />
                </span>
                <span className="mt-1 text-sm text-fg-muted">{text}</span>
              </Link>
            </li>
          ))}
        </ul>
      </main>

      <footer>
        <ControlPlaneStatus />
      </footer>
    </div>
  );
}
