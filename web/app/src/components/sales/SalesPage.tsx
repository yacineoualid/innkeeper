// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { salesSection, salesSections } from "../../lib/sales.ts";
import { BankPage } from "../billing/BankPage.tsx";
import { BillsPage } from "../billing/BillsPage.tsx";
import { BooksPage } from "../billing/BooksPage.tsx";
import { GatewayPage } from "../billing/GatewayPage.tsx";
import { LatePage } from "../billing/LatePage.tsx";
import { NumbersPage } from "../billing/NumbersPage.tsx";
import { RenewalsPage } from "../billing/RenewalsPage.tsx";
import { DomainsPage } from "../domains/DomainsPage.tsx";
import { SectionRow, sectionClasses } from "../SectionRow.tsx";
import { ProductList } from "./ProductList.tsx";
import { SellerForm } from "./SellerForm.tsx";
import { ShopPage } from "./ShopPage.tsx";
import { TaxesPage } from "./TaxesPage.tsx";
import { TermsList } from "./TermsList.tsx";
import { VouchersPage } from "./VouchersPage.tsx";

/** What the host sells, at which prices and as whom (ADR-0045). */
export function SalesPage({
  section,
  canManage,
}: {
  /** The last part of the address. */
  section?: string;
  canManage: boolean;
}) {
  const current = salesSection(section);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Sales</h1>
        <p className="text-fg-muted">
          What you sell, at which prices, on which terms, and as whom, and the bills for it.
        </p>
      </div>
      <SectionRow label="Sections of sales" current={current}>
        {salesSections.map((s) => (
          <li key={s.id}>
            <Link
              to="/console/sales/{-$section}"
              params={{ section: s.id === "products" ? undefined : s.id }}
              aria-current={s.id === current ? "page" : undefined}
              className={sectionClasses(s.id === current)}
            >
              {s.label}
            </Link>
          </li>
        ))}
      </SectionRow>
      {current === "products" && <ProductList canManage={canManage} />}
      {current === "shop" && <ShopPage canManage={canManage} />}
      {current === "vouchers" && <VouchersPage canManage={canManage} />}
      {current === "domains" && <DomainsPage canManage={canManage} />}
      {current === "renewals" && <RenewalsPage canManage={canManage} />}
      {current === "bills" && <BillsPage canManage={canManage} />}
      {current === "payments" && <BankPage canManage={canManage} />}
      {current === "not-paid" && <LatePage canManage={canManage} />}
      {current === "ways-to-pay" && <GatewayPage canManage={canManage} />}
      {current === "numbers" && <NumbersPage />}
      {current === "books" && <BooksPage />}
      {current === "taxes" && <TaxesPage canManage={canManage} />}
      {current === "terms" && <TermsList canManage={canManage} />}
      {current === "seller" && <SellerForm canManage={canManage} />}
      {!current && <Notice tone="warning">There is no such section.</Notice>}
    </div>
  );
}
