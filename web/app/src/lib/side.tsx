// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { createContext, type ReactNode, useContext, useState } from "react";
import { can, isStaff, type PermissionName, resells, useCurrentUser } from "./session.ts";

/** Whose customers somebody looks after in the console: those of the host, or of a reseller (ADR-0068). */
export interface Side {
  /** The reseller; empty for the host. */
  resellerId: string;
  /** The reseller's name. */
  name: string;
  /** Whether they work for the host, and so see everything. */
  staff: boolean;
  /** What they may do for the customers whom they look after. */
  can: (permission: PermissionName) => boolean;
  /** Whether the host has stopped the reseller: then they change nothing (ADR-0068, decision 14). */
  stopped: boolean;
  /** The firm as which the reseller sells here (ADR-0069); empty for none, and for the host. */
  firmId: string;
  /** They are no reseller any more, and have the books of what they sold. */
  former: boolean;
}

/**
 * The resellers whose people somebody is one of, and those who were one and sold here: their owners still look
 * after the books. Whoever looks as a customer is only that.
 */
export const resellersOf = (me: GetCurrentUserResponse | undefined) =>
  me && !isStaff(me) && !me.look ? me.customers.filter(resells) : [];

const Chosen = createContext<{
  id: string;
  choose: (id: string) => void;
  me?: GetCurrentUserResponse;
}>({
  id: "",
  choose: () => {},
});

const key = "innkeeper.reseller";

/**
 * Keeps which reseller somebody works for, if there are several, and who they are. The pages of a firm read
 * that anew, as they have a transport of their own (ForFirm), and nobody is to be taken for the host meanwhile.
 */
export function SideProvider({ children }: { children: ReactNode }) {
  const me = useCurrentUser().data;
  const [id, setId] = useState(() => sessionStorage.getItem(key) ?? "");
  const choose = (next: string) => {
    sessionStorage.setItem(key, next);
    setId(next);
  };
  return <Chosen value={{ id, choose, me }}>{children}</Chosen>;
}

export function useSide(): Side & { choose: (id: string) => void } {
  const known = useContext(Chosen);
  const { id, choose } = known;
  const here = useCurrentUser().data;
  const me = known.me ?? here;
  const mine = resellersOf(me);
  const reseller = mine.find((r) => r.customerId === id) ?? mine[0];
  if (!reseller) {
    return {
      resellerId: "",
      name: "",
      // Nobody else sees the console.
      staff: true,
      can: (permission) => can(me, permission),
      stopped: false,
      firmId: "",
      former: false,
      choose,
    };
  }
  return {
    resellerId: reseller.customerId,
    name: reseller.name,
    staff: false,
    can: (permission) => reseller.resellerPermissions.includes(permission),
    stopped: reseller.resellerStopped,
    firmId: reseller.firmId,
    former: !reseller.reseller,
    choose,
  };
}
