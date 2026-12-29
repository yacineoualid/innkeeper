// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Brands } from "../../components/brands/Brands.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/brands")({ component: BrandsPage });

/** How the host looks to its customers (ADR-0067). */
function BrandsPage() {
  const { can, staff } = useSide();
  if (!can(Permission.BrandsManage))
    return <Notice tone="warning">Your role does not include brands.</Notice>;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">{staff ? "Brands" : "Name and look"}</h1>
        <p className="text-fg-muted">
          The name, the colours and the address under which your customers know you.
          {staff &&
            " With several, one installation looks like several hosts. The console looks the same everywhere."}
        </p>
      </div>
      <Brands />
    </div>
  );
}
