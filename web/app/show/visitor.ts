// SPDX-License-Identifier: AGPL-3.0-only

/** Who goes through the show house: a customer, or the one who runs the host. */
export type Visitor = "anna" | "jonas";

const key = "ik-show-visitor";

/**
 * Whoever the address names, such as /panel?as=anna, and from then on in this tab. Otherwise the one
 * to whom the first page belongs.
 */
export function visitor(): Visitor {
  const address = new URL(location.href);
  const known = address.searchParams.get("as") ?? sessionStorage.getItem(key);
  const who =
    known === "anna" || known === "jonas"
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
