// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Customer, CustomerService, FindService } from "@innkeeper/api";
import { Permission } from "./session.ts";
import { Feature, useInstallation } from "./setup.ts";
import { useSide } from "./side.tsx";

/** What belongs to a customer and has a page of its own behind theirs, with what it is called. */
export const customerParts = {
  projects: "Projects",
  products: "What they have",
  bills: "Bills and payments",
  address: "For their bills",
  terms: "What they agreed to",
  people: "People",
  programs: "Programs",
  places: "Places for projects",
  brand: "How the panel looks for them",
  reseller: "Selling in turn",
} as const;

export type CustomerPart = keyof typeof customerParts;

export const customerPart = (text: string | undefined): CustomerPart | undefined =>
  text !== undefined && Object.hasOwn(customerParts, text) ? (text as CustomerPart) : undefined;

/** One of the customers whom somebody looks after, and what they may do with them. */
export function useOneCustomer(id: string) {
  const side = useSide();
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const of = { resellerId: side.resellerId };
  const all = useQuery(CustomerService.method.listCustomers, of);
  const glances = useQuery(FindService.method.glanceAtCustomers, of, {
    retry: false,
    refetchInterval: 60_000,
  });
  const customer: Customer | undefined = all.data?.customers.find((c) => c.id === id);
  // The host sells to its own customers, and not to those of a reseller. A reseller may do so here, too.
  const hosts = side.staff && customer?.resellerId === "";
  return {
    side,
    all,
    customer,
    glance: glances.data?.customers.find((g) => g.customerId === id),
    hosts,
    /** Whoever looks sells to them, and may read what. */
    sells: sells && side.can(Permission.SalesRead) && (hosts || side.firmId !== ""),
    firm: hosts ? (customer?.sellerId ?? "") : side.firmId,
  };
}
