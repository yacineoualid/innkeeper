// SPDX-License-Identifier: AGPL-3.0-only

import { customersWith, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { UnreadNews } from "../answers/News.tsx";
import { StatusNotices } from "../answers/Status.tsx";
import { TermsAsked } from "../sales/OwnTerms.tsx";

/** What the host has to say to a customer, and what they have to agree to: on their first page. */
export function ForYou() {
  const me = useCurrentUser().data;
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  if (!me || isStaff(me)) return null;
  const owned = sells ? customersWith(me, Permission.BillingRead) : [];
  return (
    <>
      {!me.look && (
        <>
          <StatusNotices />
          <UnreadNews />
        </>
      )}
      {owned.map((c) => (
        <TermsAsked
          key={c.customerId}
          customerId={c.customerId}
          name={owned.length === 1 ? undefined : c.name}
        />
      ))}
    </>
  );
}
