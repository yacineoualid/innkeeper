// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Customer, HostingService } from "@innkeeper/api";
import { Notice, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { ForFirm } from "../../../lib/firm.tsx";
import { type CustomerPart, customerParts, useOneCustomer } from "../../../lib/oneCustomer.ts";
import { named } from "../../../lib/resellers.ts";
import { Permission } from "../../../lib/session.ts";
import { CustomerAccount } from "../../billing/CustomerAccount.tsx";
import { CustomerBrand } from "../../brands/CustomerBrand.tsx";
import { Looks } from "../../people/Looks.tsx";
import { People } from "../../people/People.tsx";
import { Programs } from "../../programs/Programs.tsx";
import { CustomerReseller } from "../../resellers/CustomerReseller.tsx";
import { CustomerBuyer } from "../../sales/CustomerBuyer.tsx";
import { CustomerProducts } from "../../sales/CustomerProducts.tsx";
import { CustomerTerms } from "../../sales/CustomerTerms.tsx";
import { Places } from "../Places.tsx";
import { NoCustomer } from "./OneCustomer.tsx";
import { Projects } from "./Projects.tsx";

/** One part of what belongs to a customer, with all that one can do there. */
export function PartOfCustomer({
  id,
  part,
  myId,
}: {
  id: string;
  part: CustomerPart;
  myId: string | undefined;
}) {
  const { side, all, customer: c, hosts, sells, firm } = useOneCustomer(id);
  const { can } = side;
  const projects = useQuery(HostingService.method.listAccounts, {
    resellerId: side.resellerId,
  }).data?.accounts.filter((a) => a.customerId === id);
  if (all.error) return <Notice tone="danger">{errorMessage(all.error)}</Notice>;
  if (all.isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!c) return <NoCustomer />;
  const canManage = can(Permission.CustomersManage);
  const refetch = all.refetch;
  const programs = can(Permission.ProgramsManage);
  const people = can(Permission.PeopleManage);
  const ofFirm = (inside: ReactNode) =>
    sells && (
      // What they can have is up to the firm from which they buy.
      <ForFirm id={firm} resellerId={side.resellerId}>
        {inside}
      </ForFirm>
    );
  const has: Record<CustomerPart, ReactNode> = {
    projects: (
      <Projects
        customer={c}
        others={named(all.data.customers).filter((o) => o.id !== id)}
        mayBeHosts={side.staff}
        canMove={canManage}
        canCreate={can(Permission.ProjectsManage)}
        onChange={refetch}
      />
    ),
    products: ofFirm(<CustomerProducts customer={c} />),
    bills: ofFirm(<CustomerAccount customer={c} />),
    address: ofFirm(<CustomerBuyer customer={c} />),
    terms: ofFirm(<CustomerTerms customer={c} />),
    people: (
      <>
        <People
          place={{ customerId: id }}
          head={(action) => (
            <PageHead
              title={customerParts.people}
              back={<ToCustomer customer={c} />}
              actions={action}
            />
          )}
          projects={projects ?? []}
          nobody="Nobody has accepted an invitation yet."
          canManage={people}
          myId={myId}
        />
        {people && (
          <Looks
            customerId={id}
            title={side.staff ? "Who of the staff looked" : "Who looked"}
            intro={`The owners of ${c.name} read the same on their page People.`}
          />
        )}
      </>
    ),
    programs: programs && (
      <>
        <Programs
          customerId={id}
          title="Programs"
          intro={`Programs of ${c.name}, with keys of their own. Its owners make them on their page Programs, and you can stop them.`}
        />
        {side.staff && c.reseller && (
          <Programs
            resellerId={id}
            title="Programs for their customers"
            intro={`They do with the customers of ${c.name} what its owners can. These make them on their page Programs, and you can stop them.`}
          />
        )}
      </>
    ),
    places: <Places customer={c} canManage={canManage} />,
    brand: hosts && (
      <CustomerBrand customer={c} canManage={can(Permission.BrandsManage)} onChange={refetch} />
    ),
    reseller: side.staff && (
      <CustomerReseller
        customer={c}
        all={all.data.customers}
        canManage={canManage}
        onChange={refetch}
      />
    ),
  };
  return (
    <div className="flex flex-col gap-5">
      {/* That of the people has a button in its head. */}
      {part !== "people" && (
        <PageHead title={customerParts[part]} back={<ToCustomer customer={c} />} />
      )}
      {has[part] || <Notice tone="warning">Your role does not include this.</Notice>}
    </div>
  );
}

const ToCustomer = ({ customer: c }: { customer: Customer }) => (
  <Link to="/console/customers/$customerId" params={{ customerId: c.id }}>
    {c.name}
  </Link>
);
