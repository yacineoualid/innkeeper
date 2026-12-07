// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { PasskeyList } from "../../components/account/PasskeyList.tsx";
import { SessionList } from "../../components/account/SessionList.tsx";

export const Route = createFileRoute("/console/account")({ component: AccountPage });

function AccountPage() {
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">Your account</h1>
      <PasskeyList />
      <SessionList />
    </div>
  );
}
