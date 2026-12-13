// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";
import { PanelHome } from "../../components/panel/PanelHome.tsx";

export const Route = createFileRoute("/panel/")({ component: Panel });

const nav: NavItem[] = [
  { label: "Home", to: "/panel" },
  { label: "Sites", milestone: "P2" },
  { label: "Email", milestone: "P2" },
  { label: "Domains", milestone: "P3" },
  { label: "Billing", milestone: "P3" },
  { label: "Support", milestone: "P3" },
];

function Panel() {
  return (
    <AreaShell area="Customer panel" nav={nav}>
      <PanelHome />
    </AreaShell>
  );
}
