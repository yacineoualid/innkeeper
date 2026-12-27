// SPDX-License-Identifier: AGPL-3.0-only

import { AddressCard } from "./Address.tsx";
import { EmailChoices } from "./EmailChoices.tsx";
import { DeleteAccount, MyData } from "./Leaving.tsx";
import { PasskeyList } from "./PasskeyList.tsx";
import { Places } from "./Places.tsx";
import { SessionList } from "./SessionList.tsx";

/** One's own account, the same in the console and in the panel. */
export function AccountPage() {
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">Your account</h1>
      <PasskeyList />
      <AddressCard />
      <SessionList />
      <Places />
      <EmailChoices />
      <MyData />
      <DeleteAccount />
    </div>
  );
}
