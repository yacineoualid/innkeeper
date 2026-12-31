// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AppWindow, House, Mail } from "lucide-react";
import { AreaShell } from "../../components/AreaShell.tsx";
import { PanelHome } from "../../components/panel/PanelHome.tsx";
import type { NavGroup } from "../../lib/nav.ts";
import { onlyInDevelopment } from "../../lib/prototypes.ts";

/**
 * The Customer panel's design prototype, with sample data, for the design
 * review. The real panel is at /panel.
 */
export const Route = createFileRoute("/prototypes/panel")({
  beforeLoad: () => onlyInDevelopment(),
  component: PanelPrototype,
});

const menu: NavGroup[] = [
  {
    entries: [
      { label: "Home", icon: House, to: "/prototypes/panel" },
      { label: "Sites", icon: AppWindow, to: "/prototypes/panel/sites" },
      { label: "Email", icon: Mail, to: "/prototypes/panel/email" },
    ],
  },
];

function PanelPrototype() {
  return (
    <AreaShell area="Customer panel" home="/prototypes/panel" menu={menu}>
      <PanelHome />
    </AreaShell>
  );
}
