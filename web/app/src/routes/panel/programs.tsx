// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Programs } from "../../components/programs/Programs.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/programs")({ component: ProgramsPage });

/** A customer's programs, for its owners (ADR-0057). */
function ProgramsPage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.ProgramsManage);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Programs</h1>
        <p className="text-fg-muted">
          Other programs of yours can work with your projects, such as one that puts a new version
          online. Each has a name, a key, and only what you tick.
        </p>
      </div>
      {me && customers.length === 0 && (
        <Notice tone="warning">Only a customer's owners look after its programs.</Notice>
      )}
      {customers.map((c) => (
        <Programs
          key={c.customerId}
          customerId={c.customerId}
          own
          title={customers.length === 1 ? "Your programs" : c.name}
          intro={`They see what is ${c.name}'s, as far as you tick it, and nothing of others.`}
        />
      ))}
    </div>
  );
}
