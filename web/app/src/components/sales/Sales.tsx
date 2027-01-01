// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { useEffect } from "react";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { resellersOf, useSide } from "../../lib/side.tsx";
import { BeginToSell } from "./BeginToSell.tsx";
import { SalesPage } from "./SalesPage.tsx";

/** What somebody looks after of what is sold here: for the host, or for a reseller (ADR-0069). */
export function Sales({
  section,
  product,
  firm = "",
  onFirm,
}: {
  /** The last part of the address. */
  section?: string;
  /** One product, by its ID, or "new". */
  product?: string;
  /** The firm that the address names, such as one in an email. */
  firm?: string;
  /** Somebody chose another one. */
  onFirm?: () => void;
}) {
  const me = useCurrentUser().data;
  const { can, choose, firmId, former, name, resellerId } = useSide();
  // Whoever works for several resellers does so now for the one whose sales these are.
  const named = resellersOf(me).find((r) => firm !== "" && r.firmId === firm)?.customerId ?? "";
  const elsewhere = named !== "" && named !== resellerId;
  useEffect(() => {
    if (elsewhere) choose(named);
  }, [elsewhere, named, choose]);
  if (elsewhere) return <p className="text-fg-muted">Loading…</p>;
  if (resellerId !== "" && firmId === "" && can(Permission.BrandsManage)) return <BeginToSell />;
  if (!can(Permission.SalesRead))
    return <Notice tone="warning">Your role does not include sales.</Notice>;
  return (
    <SalesPage
      section={section}
      product={product}
      firmInAddress={firm}
      onFirm={onFirm}
      reseller={resellerId === "" ? undefined : { id: resellerId, firmId, name, former }}
      canManage={can(Permission.SalesManage)}
    />
  );
}
