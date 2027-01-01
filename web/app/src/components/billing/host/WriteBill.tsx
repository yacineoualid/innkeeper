// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CustomerService } from "@innkeeper/api";
import { Dialog, Door, Field, Notice, Thing, Things, thingLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { useSide } from "../../../lib/side.tsx";

/** So many are shown at once. Whoever has more writes a part of the name. */
const most = 6;

/** Asks for whom a bill is. What is on it is written on the page of that customer. */
export function WriteBill({ onClose }: { onClose: () => void }) {
  const first = useRef<HTMLInputElement>(null);
  const { resellerId, staff } = useSide();
  const { data, error } = useQuery(CustomerService.method.listCustomers, { resellerId });
  const [typed, setTyped] = useState("");
  const looked = typed.trim().toLowerCase();
  const found = (data?.customers ?? []).filter(
    (c) =>
      // Those of a reseller buy from them, and not from the host.
      (!staff || c.resellerId === "") &&
      [c.name, ...c.owners].some((t) => t.toLowerCase().includes(looked)),
  );
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && onClose()}
      title="Who is the bill for?"
      initialFocus={first}
    >
      <div className="flex flex-col gap-4">
        <Field
          ref={first}
          label="Customer"
          type="search"
          placeholder="A name, or who decides there"
          autoComplete="off"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
        />
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && found.length === 0 && (
          <p className="text-sm text-fg-muted">
            {looked ? "No customer is called that." : "There are no customers yet."}
          </p>
        )}
        {found.length > 0 && (
          <Things label="Customers">
            {found.slice(0, most).map((c) => (
              <Thing
                key={c.id}
                icon={<Door name={c.name} size="sm" quiet />}
                title={
                  <Link
                    to="/console/customers/$customerId/$part"
                    params={{ customerId: c.id, part: "bills" }}
                    state={{ asked: { open: "bill" } }}
                    className={thingLink}
                  >
                    {c.name}
                  </Link>
                }
                opens
              />
            ))}
          </Things>
        )}
        {found.length > most && (
          <p className="text-sm text-fg-muted">
            And {found.length - most} more: write a part of the name.
          </p>
        )}
      </div>
    </Dialog>
  );
}
