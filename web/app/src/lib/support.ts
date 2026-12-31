// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  DeskService,
  type GetCurrentUserResponse,
  HelpService,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { isStaff, Permission, useCurrentUser } from "./session.ts";
import { Feature, useInstallation } from "./setup.ts";
import type { Side } from "./side.tsx";

/** What a ticket can be about (ADR-0054). */
export const topicLabels: Record<TicketTopic, string> = {
  [TicketTopic.UNSPECIFIED]: "",
  [TicketTopic.TROUBLE]: "Something does not work",
  [TicketTopic.BILLING]: "Bills and contracts",
  [TicketTopic.OTHER]: "Something else",
};

export const topics = [TicketTopic.TROUBLE, TicketTopic.BILLING, TicketTopic.OTHER];

interface Look {
  label: string;
  tone: BadgeTone;
}

/** For whom a ticket waits, for whoever asked. */
export const myStates: Record<TicketState, Look> = {
  [TicketState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [TicketState.OPEN]: { label: "Your host has it", tone: "info" },
  [TicketState.ANSWERED]: { label: "Answered", tone: "success" },
  [TicketState.CLOSED]: { label: "Closed", tone: "neutral" },
};

/** The same, for the staff. */
export const deskStates: Record<TicketState, Look> = {
  [TicketState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [TicketState.OPEN]: { label: "Waits for you", tone: "lamp" },
  [TicketState.ANSWERED]: { label: "Waits for the customer", tone: "neutral" },
  [TicketState.CLOSED]: { label: "Closed", tone: "neutral" },
};

/** Whether a customer or guest can ask for help here, and what waits for them. */
export function useHelp() {
  const me = useCurrentUser().data;
  return useQuery(
    HelpService.method.readHelp,
    {},
    { enabled: !!me && !isStaff(me) && !me.look, retry: false },
  ).data;
}

/** How many tickets wait for the host or for a reseller, for the menu of those who answer them. */
export function useWaitingTickets(me: GetCurrentUserResponse | undefined, side: Side) {
  const installation = useInstallation().data;
  return useQuery(
    DeskService.method.countTickets,
    { resellerId: side.resellerId },
    {
      enabled:
        !!me &&
        (side.resellerId !== "" || isStaff(me)) &&
        side.can(Permission.SupportRead) &&
        !!installation?.features.includes(Feature.Support),
      refetchInterval: 60_000,
      retry: false,
    },
  ).data?.open;
}
