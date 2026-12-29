// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { createContext, type ReactNode, useContext, useState } from "react";
import { can, isStaff, type PermissionName, useCurrentUser } from "./session.ts";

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
}

/** The resellers whose people somebody is one of. Whoever looks as a customer is only that. */
export const resellersOf = (me: GetCurrentUserResponse | undefined) =>
  me && !isStaff(me) && !me.look ? me.customers.filter((c) => c.reseller) : [];

const Chosen = createContext<{ id: string; choose: (id: string) => void }>({
  id: "",
  choose: () => {},
});

const key = "innkeeper.reseller";

/** Keeps which reseller somebody works for, if there are several. */
export function SideProvider({ children }: { children: ReactNode }) {
  const [id, setId] = useState(() => sessionStorage.getItem(key) ?? "");
  const choose = (next: string) => {
    sessionStorage.setItem(key, next);
    setId(next);
  };
  return <Chosen value={{ id, choose }}>{children}</Chosen>;
}

export function useSide(): Side & { choose: (id: string) => void } {
  const me = useCurrentUser().data;
  const { id, choose } = useContext(Chosen);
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
      choose,
    };
  }
  return {
    resellerId: reseller.customerId,
    name: reseller.name,
    staff: false,
    can: (permission) => reseller.resellerPermissions.includes(permission),
    stopped: reseller.resellerStopped,
    choose,
  };
}
