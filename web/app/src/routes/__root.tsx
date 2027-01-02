// SPDX-License-Identifier: AGPL-3.0-only

import { createRootRoute, Link, Outlet, useLocation } from "@tanstack/react-router";
import { useEffect } from "react";
import { Logo } from "../components/Logo.tsx";
import { FaceContext, hasLook, isOurs, pageFace, wear } from "../lib/brand.ts";
import { lookFace } from "../lib/look.ts";
import { useToldPages } from "../lib/told.ts";

export const Route = createRootRoute({
  component: Root,
  notFoundComponent: NotFound,
});

/** The console is Innkeeper's, and all else that of whoever has this address (ADR-0067). */
function Root() {
  const ours = useLocation({ select: (l) => isOurs(l.pathname) });
  // Whoever looks at a customer's panel sees it as that customer does.
  const theirs = lookFace() ?? pageFace;
  const face = !ours && hasLook(theirs) ? theirs : undefined;
  useEffect(() => wear(face), [face]);
  useToldPages(face?.name || "Innkeeper");
  return (
    <FaceContext value={face}>
      <Outlet />
    </FaceContext>
  );
}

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
