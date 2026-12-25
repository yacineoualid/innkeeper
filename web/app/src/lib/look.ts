// SPDX-License-Identifier: AGPL-3.0-only

import { ConnectError, type Interceptor } from "@connectrpc/connect";
import { CustomerService, type Look, LookOverSchema } from "@innkeeper/api";

/**
 * A look at a customer's panel (ADR-0034, decision 17): a member of the staff
 * sees it as the customer does. It is kept for this tab only, and each call
 * says that it belongs to it, so the control plane answers as to a customer.
 */
interface OpenLook {
  id: string;
  customerId: string;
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
export function enterLook(look: Look, customerId: string, go = goTo) {
  window.sessionStorage.setItem(key, JSON.stringify({ id: look.id, customerId }));
  go("/panel");
}

/** Goes back to the customer's page in the console, as oneself. */
export function leaveLook(go = goTo) {
  const look = openLook();
  window.sessionStorage.removeItem(key);
  go(look ? `/console/customers/${look.customerId}` : "/");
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
