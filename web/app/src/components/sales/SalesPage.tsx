// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ForFirm, firmName, useFirmChoice } from "../../lib/firm.tsx";
import { salesSection, salesSections } from "../../lib/sales.ts";
import { BankPage } from "../billing/BankPage.tsx";
import { BillsPage } from "../billing/BillsPage.tsx";
import { BooksPage } from "../billing/BooksPage.tsx";
import { GatewayPage } from "../billing/GatewayPage.tsx";
import { LatePage } from "../billing/LatePage.tsx";
import { NumbersPage } from "../billing/NumbersPage.tsx";
import { RenewalsPage } from "../billing/RenewalsPage.tsx";
import { DomainsPage } from "../domains/DomainsPage.tsx";
import { OldBillingPage } from "../oldbilling/OldBillingPage.tsx";
import { SectionRow, sectionClasses } from "../SectionRow.tsx";
import { NewSites } from "../setup/NewSites.tsx";
import { Firms } from "./Firms.tsx";
import { ProductList } from "./ProductList.tsx";
import { SellerForm } from "./SellerForm.tsx";
import { ShopPage } from "./ShopPage.tsx";
import { TaxesPage } from "./TaxesPage.tsx";
import { TermsList } from "./TermsList.tsx";
import { VouchersPage } from "./VouchersPage.tsx";

/** A reseller as whoever sells to their customers here (ADR-0069). */
export interface SellingReseller {
  id: string;
  firmId: string;
  name: string;
  /** They are no reseller any more, and have the books of what they sold. */
  former: boolean;
}

/** What the host or a reseller sells, at which prices and as whom (ADR-0045). */
export function SalesPage({
  section,
  firmInAddress,
  reseller,
  onFirm,
  canManage,
}: {
  /** The last part of the address. */
  section?: string;
  /** The firm that the address names, if several sell here. */
  firmInAddress?: string;
  /** Whose sales these are; undefined for the host. */
  reseller?: SellingReseller;
  /** Somebody chose another one. */
  onFirm?: () => void;
  canManage: boolean;
}) {
  const current = salesSection(section);
  // A reseller is one firm, and hears nothing of the others.
  const { firm, firms, waits, choose, refetch } = useFirmChoice(firmInAddress, !reseller);
  const go = (id: string) => {
    choose(id);
    onFirm?.();
  };
  // Only the first one sells domains.
  const domains = !reseller && (!firm || firm.first);
  const sections = salesSections.filter(
    (s) => (s.id !== "domains" || domains) && (s.id !== "whmcs" || !reseller),
  );
  if (waits) return <p className="text-fg-muted">Loading…</p>;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Sales</h1>
        <p className="text-fg-muted">
          What you sell, at which prices, on which terms, and as whom, and the bills for it.
        </p>
      </div>
      {reseller?.former && (
        <Notice tone="info">
          You are no reseller here any more, so nothing new is sold. Money can still come, and you
          may have to show the books for years: take them along under Books.
        </Notice>
      )}
      {firm && (
        <div className="max-w-sm">
          <SelectField
            label="Firm"
            hint="Each has its own products, bills, books and settings."
            value={firm.id}
            onChange={(e) => go(e.target.value)}
          >
            {firms.map((f) => (
              <option key={f.id} value={f.id}>
                {firmName(f)}
              </option>
            ))}
          </SelectField>
        </div>
      )}
      <SectionRow label="Sections of sales" current={current}>
        {sections.map((s) => (
          <li key={s.id}>
            <Link
              to="/console/sales/{-$section}"
              params={{ section: s.id === "products" ? undefined : s.id }}
              activeOptions={{ exact: true }}
              aria-current={s.id === current ? "page" : undefined}
              className={sectionClasses(s.id === current)}
            >
              {s.label}
            </Link>
          </li>
        ))}
      </SectionRow>
      {/* All of it is about that firm, and begins anew with another one. */}
      <ForFirm
        key={reseller?.firmId ?? firm?.id}
        id={reseller?.firmId ?? firm?.id ?? ""}
        resellerId={reseller?.id}
      >
        {current === "products" && <ProductList canManage={canManage} />}
        {current === "shop" && <ShopPage canManage={canManage} ofReseller={!!reseller} />}
        {/* The host has the same among its settings. */}
        {current === "shop" && reseller && !reseller.former && (
          <NewSites canManage={canManage} ofReseller />
        )}
        {current === "vouchers" && <VouchersPage canManage={canManage} />}
        {current === "domains" &&
          (domains ? (
            <DomainsPage canManage={canManage} />
          ) : reseller ? (
            <Notice tone="info">Domains are sold by your host alone for now.</Notice>
          ) : (
            <Notice tone="info">
              Domains are sold by {firmName(firms.find((f) => f.first))} alone for now.
            </Notice>
          ))}
        {current === "renewals" && <RenewalsPage canManage={canManage} />}
        {current === "bills" && <BillsPage canManage={canManage} />}
        {current === "payments" && <BankPage canManage={canManage} />}
        {current === "not-paid" && <LatePage canManage={canManage} />}
        {current === "ways-to-pay" && <GatewayPage canManage={canManage} />}
        {current === "numbers" && <NumbersPage />}
        {current === "books" && <BooksPage />}
        {current === "taxes" && <TaxesPage canManage={canManage} />}
        {current === "terms" && <TermsList canManage={canManage} />}
        {current === "seller" && <SellerForm canManage={canManage} onSaved={refetch} />}
        {current === "whmcs" &&
          (reseller ? (
            <Notice tone="info">Only your host can do that for now.</Notice>
          ) : (
            <OldBillingPage canManage={canManage} />
          ))}
        {!current && <Notice tone="warning">There is no such section.</Notice>}
      </ForFirm>
      {current === "seller" && canManage && !reseller && (
        <Firms firms={firms} onChange={refetch} onAdded={go} />
      )}
    </div>
  );
}
