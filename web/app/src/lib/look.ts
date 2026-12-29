// SPDX-License-Identifier: AGPL-3.0-only

import { ConnectError, type Interceptor } from "@connectrpc/connect";
import { CustomerService, type Face, type Look, LookOverSchema } from "@innkeeper/api";
import { parseFace, writeFace } from "./brand.ts";

/**
 * A look at a customer's panel (ADR-0034, decision 17): a member of the staff
 * sees it as the customer does. It is kept for this tab only, and each call
 * says that it belongs to it, so the control plane answers as to a customer.
 */
interface OpenLook {
  id: string;
  customerId: string;
  /** Where one goes on afterwards, if that is not the customer's page. */
  back?: string;
  /** How the panel looks to the customer, as JSON. */
  face?: string;
}

/** Where a look begins, and where one goes on afterwards. */
export interface LookWay {
  to?: string;
  back?: string;
}

const key = "innkeeper-look";
const header = "Innkeeper-Look";

function openLook(): OpenLook | undefined {
  try {
    const kept = window.sessionStorage.getItem(key);
    return kept ? (JSON.parse(kept) as OpenLook) : undefined;
  } catch {
    return undefined;
  }
}

/** Goes to the panel as the customer sees it. The page loads anew, with nothing of before. */
export function enterLook(look: Look, customerId: string, { to, back }: LookWay = {}, go = goTo) {
  window.sessionStorage.setItem(
    key,
    JSON.stringify({ id: look.id, customerId, back, face: look.face && writeFace(look.face) }),
  );
  go(to ?? "/panel");
}

let seen: { json?: string; face?: Face } = {};

/** How the panel looks to the customer at whose panel one looks; undefined if one does not. */
export function lookFace(): Face | undefined {
  const json = openLook()?.face;
  // The same one each time, for whoever compares.
  if (json !== seen.json) seen = { json, face: json ? parseFace(json) : undefined };
  return seen.face;
}

/** Goes back to where one was in the console, or to the customer's page there, as oneself. */
export function leaveLook(go = goTo) {
  const look = openLook();
  window.sessionStorage.removeItem(key);
  go(look ? (look.back ?? `/console/customers/${look.customerId}`) : "/");
}

function goTo(address: string) {
  window.location.assign(address);
}

/** Has each call say that it belongs to the look, if there is one, and leaves it once it is over. */
export const sendLook: Interceptor = (next) => async (request) => {
  const look = openLook();
  if (look && request.method !== CustomerService.method.endLook) {
    request.header.set(header, look.id);
  }
  try {
    return await next(request);
  } catch (error) {
    if (look && error instanceof ConnectError && error.findDetails(LookOverSchema).length > 0) {
      // Others that were under way say the same: the first one leaves.
      if (openLook()?.id === look.id) leaveLook();
    }
    throw error;
  }
};
