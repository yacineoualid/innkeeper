// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";
import { PanelHome } from "../../components/panel/PanelHome.tsx";
import { onlyInDevelopment } from "../../lib/prototypes.ts";

/**
 * The Customer panel's design prototype, with sample data, for the design
 * review. The real panel is at /panel.
 */
export const Route = createFileRoute("/prototypes/panel")({
  beforeLoad: () => onlyInDevelopment(),
  component: PanelPrototype,
});

const nav: NavItem[] = [
  { label: "Home", to: "/prototypes/panel" },
  { label: "Sites", milestone: "P2" },
  { label: "Email", milestone: "P2" },
  { label: "Domains", milestone: "P3" },
  { label: "Billing", milestone: "P3" },
  { label: "Support", milestone: "P3" },
];

function PanelPrototype() {
  return (
    <AreaShell area="Customer panel" nav={nav}>
      <PanelHome />
    </AreaShell>
  );
}
