// SPDX-License-Identifier: AGPL-3.0-only

import { useNeeds } from "../../lib/needs.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { UnreadNews } from "../answers/News.tsx";
import { StatusNotices } from "../answers/Status.tsx";
import { FirstNeeds } from "../needs/Needs.tsx";

/** What needs a customer, and what the host has to say to them: on their first page. */
export function ForYou() {
  const me = useCurrentUser().data;
  const needs = useNeeds().data?.needs ?? [];
  if (!me || isStaff(me)) return null;
  return (
    <>
      {!me.look && (
        <>
          <StatusNotices />
          <UnreadNews />
        </>
      )}
      <FirstNeeds needs={needs} all="/panel/needs" />
    </>
  );
}
