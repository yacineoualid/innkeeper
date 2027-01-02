// SPDX-License-Identifier: AGPL-3.0-only

import { Columns, PageHead } from "@innkeeper/ui";
import { useCurrentUser } from "../../lib/session.ts";
import { AddressCard } from "./Address.tsx";
import { EmailChoices } from "./EmailChoices.tsx";
import { YourData } from "./Leaving.tsx";
import { PasskeyList } from "./PasskeyList.tsx";
import { Places } from "./Places.tsx";
import { SessionList } from "./SessionList.tsx";

/** One's own account, the same in the console and in the panel. */
export function AccountPage() {
  const name = useCurrentUser().data?.user?.name;
  return (
    <div className="flex flex-col gap-6">
      <PageHead title={name || "Your account"}>
        How you get in, and what we write to you about.
      </PageHead>
      <Columns
        beside={
          <>
            <EmailChoices />
            <YourData />
          </>
        }
      >
        <PasskeyList />
        <AddressCard />
        <SessionList />
        <Places />
      </Columns>
    </div>
  );
}
