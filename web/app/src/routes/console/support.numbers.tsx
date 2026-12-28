// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { SupportNumbers } from "../../components/support/SupportNumbers.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/support/numbers")({ component: NumbersOfSupport });

/** How the support desk does. */
function NumbersOfSupport() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <p>
          <Link to="/console/support" className="text-sm underline underline-offset-4">
            Support
          </Link>
        </p>
        <h1 className="font-semibold text-2xl">Numbers of the support</h1>
        <p className="text-fg-muted">How many ask, and how soon they are answered.</p>
      </div>
      {can(me, Permission.SupportRead) ? (
        <SupportNumbers />
      ) : (
        <Notice tone="warning">Your role does not include tickets.</Notice>
      )}
    </div>
  );
}
