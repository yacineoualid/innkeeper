// SPDX-License-Identifier: AGPL-3.0-only

import { buttonClasses } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

/** What one comes here to begin. */
export function Begins() {
  const { can } = useSide();
  const customers = useInstallation().data?.features.includes(Feature.Customers) ?? false;
  if (!customers) return null;
  return (
    <>
      {can(Permission.SupportAnswer) && (
        <Link to="/console/support" search={{ write: true }} className={buttonClasses()}>
          Write to a customer
        </Link>
      )}
      {can(Permission.CustomersManage) && (
        <Link
          to="/console/customers"
          state={{ asked: { open: "customer" } }}
          className={buttonClasses({ variant: "primary" })}
        >
          New customer
        </Link>
      )}
    </>
  );
}
