// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { NeedsPage } from "../../components/needs/NeedsPage.tsx";
import { useMenuHere } from "../../lib/menuHere.ts";

export const Route = createFileRoute("/console/needs")({ component: Page });

function Page() {
  return <NeedsPage groups={useMenuHere()} home="/console" />;
}
