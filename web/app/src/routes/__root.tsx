// SPDX-License-Identifier: AGPL-3.0-only

import { createRootRoute, Link, Outlet } from "@tanstack/react-router";
import { Logo } from "../components/Logo.tsx";

export const Route = createRootRoute({
  component: Outlet,
  notFoundComponent: NotFound,
});

function NotFound() {
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center gap-4 px-6 text-center">
      <Logo />
      <h1 className="text-2xl font-semibold">This page does not exist</h1>
      <p className="text-fg-muted">The address may be mistyped, or the page has moved.</p>
      <Link to="/" className="font-medium text-primary-fg underline underline-offset-4">
        Go to the start page
      </Link>
    </main>
  );
}
