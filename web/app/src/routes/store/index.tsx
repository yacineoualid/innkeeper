// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";
import { Checkout } from "../../components/store/Checkout.tsx";

export const Route = createFileRoute("/store/")({ component: Store });

const nav: NavItem[] = [
  { label: "Order hosting", to: "/store" },
  { label: "Domains", milestone: "P3" },
  { label: "Cart", milestone: "P3" },
];

function Store() {
  return (
    <AreaShell area="Storefront" nav={nav}>
      <Checkout />
    </AreaShell>
  );
}
