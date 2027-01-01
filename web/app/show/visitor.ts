// SPDX-License-Identifier: AGPL-3.0-only

import { type CustomerOfHouse, customers } from "./house.ts";

/**
 * Who goes through the show house: a customer, by the first name of its owner; Jonas, who runs the host; or Olga,
 * who has just installed Innkeeper on a server of hers; or Mara, who has no account anywhere.
 */
export type Visitor = "jonas" | "mara" | "olga" | (string & {});

/** Those who own nothing here: both hosts, and Mara, whom nobody knows. */
const others = ["jonas", "mara", "olga"];

/** The first names of the owners, with whom one can go. */
const ownerOf = (who: string) => customers.find((c) => c.owner.toLowerCase().startsWith(`${who} `));

const key = "ik-show-visitor";

/**
 * Whoever the address names, such as /panel?as=anna, and from then on in this tab. Otherwise the one
 * to whom the first page belongs.
 */
export function visitor(): Visitor {
  const address = new URL(location.href);
  const known = address.searchParams.get("as") ?? sessionStorage.getItem(key);
  const who =
    known && (others.includes(known) || ownerOf(known))
      ? known
      : location.pathname.startsWith("/console")
        ? "jonas"
        : "anna";
  sessionStorage.setItem(key, who);
  // The pages compare addresses with their links, and none of these has it.
  if (address.searchParams.has("as")) {
    address.searchParams.delete("as");
    history.replaceState(history.state, "", address);
  }
  return who;
}

/** The customer that the visitor owns; none for a host, who sees them all. */
export const asCustomer = (): CustomerOfHouse | undefined => ownerOf(visitor());
