// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Brands } from "../../components/brands/Brands.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/brands")({ component: BrandsPage });

/** How the host looks to its customers (ADR-0067). */
function BrandsPage() {
  const me = useCurrentUser().data;
  if (me && !can(me, Permission.BrandsManage))
    return <Notice tone="warning">Your role does not include brands.</Notice>;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Brands</h1>
        <p className="text-fg-muted">
          The name, the colours and the address under which your customers know you. With several,
          one installation looks like several hosts. The console looks the same everywhere.
        </p>
      </div>
      {me && <Brands />}
    </div>
  );
}
