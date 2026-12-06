// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";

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

function ConsoleLayout() {
  return (
    <AreaShell area="Admin console" nav={nav}>
      <Outlet />
    </AreaShell>
  );
}
