// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { useAi } from "./ai.ts";
import { useSellsDomains } from "./firm.tsx";
import { consoleNav, type NavGroup } from "./nav.ts";
import { can, isStaff, Permission } from "./session.ts";
import { Feature, useInstallation } from "./setup.ts";
import { useSide } from "./side.tsx";
import { useWaitingTickets } from "./support.ts";

/** The menu of the staff, wherever they are: they look after projects in the panel. */
export function useStaffMenu(me: GetCurrentUserResponse | undefined): NavGroup[] {
  const installation = useInstallation().data;
  const path = useLocation({ select: (l) => l.pathname });
  const staff = !!me && isStaff(me);
  const ai = useAi(staff ? me : undefined);
  const tickets = useWaitingTickets(staff ? me : undefined, useSide());
  // Only the pages of what is sold have a tab for domains.
  const domains = useSellsDomains(
    staff &&
      can(me, Permission.SalesRead) &&
      !!installation?.features.includes(Feature.Commerce) &&
      /^\/console\/(sales|plans)/.test(path),
  );
  return consoleNav(me, installation, { ai: ai?.ready, tickets, domains });
}
