// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AuthService } from "@innkeeper/api";
import { createFileRoute, Outlet, useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";
import { Notice } from "../../components/Form.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { errorMessage, isUnauthenticated } from "../../lib/errors.ts";

export const Route = createFileRoute("/console")({ component: ConsoleLayout });

const nav: NavItem[] = [
  { label: "Overview", to: "/console" },
  { label: "Servers", milestone: "P0" },
  { label: "Sites and apps", milestone: "P1" },
  { label: "Hosting accounts", milestone: "P2" },
  { label: "Customers and billing", milestone: "P3" },
  { label: "Support", milestone: "P3" },
  { label: "Settings", milestone: "P0" },
];

/** The Admin console frame. Only signed-in users see it. */
function ConsoleLayout() {
  const { data, error, isPending } = useQuery(AuthService.method.getCurrentUser);
  const navigate = useNavigate();
  const signedOut = isUnauthenticated(error);

  // Send people who are not signed in (or whose session ended) to sign-in,
  // then back here. Runs once per change; a <Navigate> element would run on
  // every render and loop while the location changes.
  useEffect(() => {
    if (!signedOut) return;
    const here = window.location.pathname + window.location.search;
    void navigate({ to: "/sign-in", search: { redirect: here }, replace: true });
  }, [signedOut, navigate]);

  if (signedOut) return null;
  if (error) {
    return (
      <div className="mx-auto max-w-md px-6 py-24">
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </div>
    );
  }
  if (isPending || !data.user) {
    return (
      <p role="status" className="px-6 py-24 text-center text-fg-muted">
        Loading…
      </p>
    );
  }
  return (
    <AreaShell area="Admin console" nav={nav} account={<UserMenu user={data.user} />}>
      <Outlet />
    </AreaShell>
  );
}
