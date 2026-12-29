// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { type ConnectRouter, createRouterTransport } from "@connectrpc/connect";
import {
  BrandService,
  CustomerSchema,
  CustomerService,
  type GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  type GiveCustomersRequest,
  HostingService,
  InvoiceService,
  LateService,
  ListAllInvoicesResponseSchema,
  ListBrandsResponseSchema,
  ListCustomersResponseSchema,
  ListPlansResponseSchema,
  ListResellerPlansResponseSchema,
  type ListResellersResponseSchema,
  NeedKind,
  OrderService,
  PaymentService,
  PlanService,
  ProductService,
  ReadResellerResponseSchema,
  ReadSellerResponseSchema,
  ReadShopResponseSchema,
  ResellerService,
  type SaveResellerPlanRequest,
  SellerService,
  SetupService,
  SiteAddressService,
  TldService,
  VoucherService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it } from "vitest";
import { describeResellerPlan, resellerNumbers } from "../../lib/resellers.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { Feature } from "../../lib/setup.ts";
import { SideProvider } from "../../lib/side.tsx";
import { ChooseForm } from "../billing/ChooseForm.tsx";
import { CustomerPage } from "../customers/CustomerPage.tsx";
import { CustomerReseller } from "../resellers/CustomerReseller.tsx";
import { ResellerOverview } from "../resellers/ResellerOverview.tsx";
import { ResellerPlans } from "../resellers/ResellerPlans.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Sales } from "./Sales.tsx";

const money = ["sales.read", "sales.manage", "billing.read", "billing.manage"];
const daily = ["customers.read", "customers.manage", "projects.read", "plans.read"];

type Me = MessageInitShape<typeof GetCurrentUserResponseSchema>;
type Role = NonNullable<Me["customers"]>[number];

const works = (id: string, name: string, more: Role = {}): Role => ({
  customerId: id,
  name,
  role: "owner",
  reseller: true,
  resellerPermissions: [...daily, "brands.manage", ...("firmId" in more ? money : [])],
  ...more,
});

const plan = { id: "rp1", name: "Agency", ownBrand: true, largestPlanName: "Medium" };
const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

/** What Rosa's browser gets, and what it asks for: each call with the reseller and the firm that it names. */
function show(
  ui: ReactNode,
  {
    customers = [works("agency", "Rosas Agency", { firmId: "f1" })],
    me = { customers },
    sells = true,
    firm = { sellerId: "f1", name: "Rosa Hosting", shopOpen: false },
    hasBrand = true,
  }: {
    customers?: Role[];
    me?: Me;
    sells?: boolean;
    firm?: { sellerId: string; name: string; shopOpen: boolean };
    hasBrand?: boolean;
  } = {},
) {
  const asked: string[] = [];
  const saved: SaveResellerPlanRequest[] = [];
  const given: GiveCustomersRequest[] = [];
  const transport = createRouterTransport(({ service }: ConnectRouter) => {
    signedIn(service, me);
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, {
          setupFinished: true,
          features: [Feature.Commerce, Feature.Customers, Feature.Resellers],
        }),
    });
    service(ResellerService, {
      readReseller: ({ id }) =>
        create(ReadResellerResponseSchema, {
          reseller: { id, name: "Rosas Agency", plan: { ...plan, sells }, firm, customers: 1 },
        }),
      listResellerPlans: () =>
        create(ListResellerPlansResponseSchema, { plans: [{ ...plan, sells, resellers: 1 }] }),
      saveResellerPlan: (r) => {
        saved.push(r);
        return {};
      },
      giveCustomers: (r) => {
        given.push(r);
        return { customers: r.customerIds.map((id) => ({ id })) };
      },
      listResellers: () => ({}) as MessageInitShape<typeof ListResellersResponseSchema>,
    });
    service(BrandService, {
      listBrands: () =>
        create(ListBrandsResponseSchema, {
          brands: hasBrand ? [{ id: "b1", name: "Rosa", resellerId: "agency" }] : [],
        }),
    });
    service(SellerService, {
      beginToSell: ({ resellerId }) => {
        asked.push(`beginToSell ${resellerId}`);
        return { sellerId: "f1" };
      },
      listSellers: () => {
        asked.push("listSellers");
        return {};
      },
      readSeller: ({ sellerId }) => create(ReadSellerResponseSchema, { seller: { id: sellerId } }),
    });
    service(ProductService, {
      listProducts: ({ sellerId }) => {
        asked.push(`listProducts ${sellerId}`);
        return { products: [{ id: sellerId, name: `Something of ${sellerId}` }] };
      },
    });
    service(PlanService, {
      listPlans: ({ resellerId }) => {
        asked.push(`listPlans ${resellerId}`);
        return create(ListPlansResponseSchema, {
          plans: resellerId
            ? [{ id: "own", name: "Rosas small one" }]
            : [{ id: "p1", name: "Medium" }],
        });
      },
    });
    service(TldService, {
      listTlds: () => {
        asked.push("listTlds");
        return {};
      },
    });
    service(VoucherService, { listVouchers: () => ({}) });
    service(HostingService, { listAccounts: () => ({}) });
    service(CustomerService, {
      listCustomers: ({ resellerId }) => {
        asked.push(`listCustomers ${resellerId}`);
        return create(ListCustomersResponseSchema, {
          customers: [{ id: "bakery", name: "Annas Bakery", resellerId: "agency", sellerId: "f1" }],
        });
      },
    });
    service(PaymentService, {
      readAccount: (r) => {
        asked.push(`readAccount ${r.customerId} ${r.sellerId}`);
        return { balances: [{ owed: euros(700n), overdue: euros(0n), credit: euros(0n) }] };
      },
    });
    service(InvoiceService, {
      listInvoices: () => ({}),
      listAllInvoices: ({ sellerId }) => {
        asked.push(`listAllInvoices ${sellerId}`);
        return create(ListAllInvoicesResponseSchema, {
          invoices: [
            { id: "i1", customerId: "bakery", customerName: "Annas Bakery" },
            { id: "i2", customerId: "gone", customerName: "Berts Bikes" },
          ],
        });
      },
    });
    service(LateService, { listLate: () => ({}) });
    service(OrderService, {
      readShop: () =>
        create(ReadShopResponseSchema, {
          needs: [
            { kind: NeedKind.EMAIL, missing: "Innkeeper cannot send emails yet." },
            { kind: NeedKind.ADDRESS, missing: "The panel has no address with https yet." },
            { kind: NeedKind.SITE_ADDRESSES, advice: true, missing: "New sites are at sslip.io." },
          ],
        }),
      listOrders: () => ({}),
    });
    service(SiteAddressService, {
      getNewSiteDomain: ({ sellerId }) => {
        asked.push(`getNewSiteDomain ${sellerId}`);
        return {};
      },
    });
  });
  const view = renderWithApi(
    <SideProvider>
      <StepUpProvider>
        <Known>{ui}</Known>
      </StepUpProvider>
    </SideProvider>,
    transport,
  );
  return { ...view, asked, saved, given };
}

/** The console's frame waits until it is known who signed in. */
const Known = ({ children }: { children: ReactNode }) => (useCurrentUser().data ? children : null);

describe("a reseller who sells", () => {
  beforeEach(() => sessionStorage.clear());

  it("reads what it means, and begins", async () => {
    const { asked, container } = show(<Sales />, { customers: [works("agency", "Rosas Agency")] });
    expect(await screen.findByText(/Your host does not see what you sell/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Sell here as Rosas Agency" }));
    await waitFor(() => expect(asked).toEqual(["beginToSell agency"]));
  });

  it("needs a name first, and a host who lets them", async () => {
    const customers = [works("agency", "Rosas Agency")];
    const { unmount } = show(<Sales />, { customers, hasBrand: false });
    expect(await screen.findByRole("link", { name: "Give yourself both" })).toHaveAttribute(
      "href",
      "/console/brands",
    );
    expect(screen.queryByRole("button", { name: /^Sell here as/ })).toBeNull();
    unmount();
    show(<Sales />, { customers, sells: false });
    expect(await screen.findByText(/Your host does not let you sell here/)).toBeVisible();
  });

  it("has the pages of their firm, and asks for nothing of the host's", async () => {
    const { asked, container } = show(<Sales />);
    expect(await screen.findByText("Something of f1")).toBeVisible();
    const sections = screen.getByRole("navigation", { name: "Sections of sales" });
    expect(within(sections).queryByRole("link", { name: "Domains" })).toBeNull();
    expect(screen.queryByLabelText("Firm")).toBeNull();
    // A product has one of their own plans, and is no reselling.
    await waitFor(() => expect(asked).toContain("listPlans agency"));
    expect(await screen.findByRole("option", { name: "Rosas small one" })).toBeInTheDocument();
    expect(screen.queryByLabelText(/^Reselling/)).toBeNull();
    expect(asked).not.toContain("listSellers");
    expect(asked).not.toContain("listPlans ");
    await expectAccessible(container);
  });

  it("does not ask for the host's domains to make a voucher", async () => {
    const { asked } = show(<Sales section="vouchers" />);
    await waitFor(() => expect(asked).toContain("listProducts f1"));
    expect(asked).not.toContain("listTlds");
  });

  it("sees what a shop needs, and what of it is up to the host", async () => {
    const { asked, container } = show(<Sales section="shop" />);
    const must = await screen.findByRole("list", { name: "What a shop needs" });
    expect(within(must).getByText(/That is up to your host: ask them\./)).toBeVisible();
    expect(within(must).getByRole("link", { name: "Name and look" })).toBeVisible();
    expect(await screen.findByText("Enter one below.", { exact: false })).toBeVisible();
    expect(await screen.findByRole("button", { name: "Use a domain of yours" })).toBeVisible();
    await waitFor(() => expect(asked).toContain("getNewSiteDomain f1"));
    await expectAccessible(container);
  });

  it("works for the one whose sales an email names", async () => {
    const { asked } = show(<Sales firm="f2" />, {
      customers: [
        works("agency", "Rosas Agency", { firmId: "f1" }),
        works("second", "Second Agency", { firmId: "f2" }),
      ],
    });
    expect(await screen.findByText("Something of f2")).toBeVisible();
    expect(asked).not.toContain("listProducts f1");
  });

  it("has the money of a customer on their page, and a member does not", async () => {
    const page = (
      <CustomerPage
        id="bakery"
        canManage={false}
        canManagePeople={false}
        canManagePrograms={false}
        canManageProjects={false}
        canManageBrands={false}
        myId="rosa"
      />
    );
    const { asked, unmount } = show(page);
    expect((await screen.findAllByText(/^They owe/))[0]).toHaveTextContent("€7.00");
    expect(asked).toContain("readAccount bakery f1");
    unmount();
    const member = works("agency", "Rosas Agency", {
      firmId: "f1",
      role: "member",
      resellerPermissions: daily,
    });
    const other = show(page, { customers: [member] });
    expect(await screen.findByRole("heading", { name: "Annas Bakery" })).toBeVisible();
    expect(screen.queryByText(/^They owe/)).toBeNull();
    expect(other.asked.filter((a) => a.startsWith("readAccount"))).toEqual([]);
  });

  it("can say that money is of somebody who is not theirs any more", async () => {
    show(<ChooseForm onDone={() => {}} onCancel={() => {}} />);
    expect(await screen.findByRole("option", { name: "Berts Bikes" })).toBeInTheDocument();
    expect(screen.getAllByRole("option", { name: "Annas Bakery" })).toHaveLength(1);
  });

  it("still has the books once they are no reseller any more", async () => {
    const customers = [
      works("agency", "Rosas Agency", {
        reseller: false,
        firmId: "f1",
        resellerPermissions: money,
      }),
    ];
    const { container, unmount } = show(<ResellerOverview />, { customers });
    expect(await screen.findByRole("link", { name: "take the books along" })).toBeVisible();
    await expectAccessible(container);
    unmount();
    show(<Sales />, { customers });
    expect(await screen.findByText(/You are no reseller here any more/)).toBeVisible();
  });

  it("is told what comes next", async () => {
    const customers = [works("agency", "Rosas Agency")];
    const { unmount } = show(<ResellerOverview />, { customers });
    expect(await screen.findByRole("link", { name: "Sell to them here" })).toBeVisible();
    unmount();
    show(<ResellerOverview />);
    expect(await screen.findByRole("link", { name: "Open your shop" })).toHaveAttribute(
      "href",
      "/console/sales/shop",
    );
  });
});

describe("the host of a reseller who sells", () => {
  const staff: Me = { role: "owner", permissions: [...daily, "plans.manage", "sales.read"] };
  const agency = create(CustomerSchema, { id: "agency", name: "Rosas Agency", reseller: true });
  const bakery = create(CustomerSchema, {
    id: "bakery",
    name: "Annas Bakery",
    resellerId: "agency",
  });

  it("says who may sell", async () => {
    const { saved, container } = show(<ResellerPlans canManage />, { me: staff, sells: true });
    expect(await screen.findByText(/a name of their own · and they may sell here/)).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Change Agency" }));
    let form = await screen.findByRole("form", { name: "Change Agency" });
    const may = within(form).getByLabelText("They may sell to their customers here");
    expect(may).toBeChecked();
    fireEvent.click(may);
    expect(within(form).getByText(/closes their shop with it/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(within(form).getByRole("button", { name: "Save plan" }));
    await waitFor(() => expect(saved[0]?.plan).toMatchObject({ ownBrand: true, sells: false }));
    // Without a name of their own, there is nothing at which to sell.
    fireEvent.click(await screen.findByRole("button", { name: "Change Agency" }));
    form = await screen.findByRole("form", { name: "Change Agency" });
    fireEvent.click(within(form).getByLabelText("They may have a name of their own"));
    expect(within(form).queryByLabelText("They may sell to their customers here")).toBeNull();
    fireEvent.click(within(form).getByRole("button", { name: "Save plan" }));
    await waitFor(() => expect(saved[1]?.plan).toMatchObject({ ownBrand: false, sells: false }));
  });

  it("sees that they sell, and nothing of what", async () => {
    show(
      <CustomerReseller customer={agency} all={[agency]} canManage onChange={async () => {}} />,
      {
        me: staff,
      },
    );
    expect(
      await screen.findByText(
        /They sell to their customers here, as Rosa Hosting, and their shop is closed/,
      ),
    ).toBeVisible();
  });

  it("takes a customer over, and says what ends", async () => {
    const card = (
      <CustomerReseller
        customer={bakery}
        all={[agency, bakery]}
        canManage
        onChange={async () => {}}
      />
    );
    const { given, container } = show(card, { me: staff });
    fireEvent.click(await screen.findByRole("button", { name: "Take them over…" }));
    const ends = await screen.findByLabelText("End what they have from Rosas Agency");
    expect(ends).not.toBeChecked();
    fireEvent.click(ends);
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Take Annas Bakery over" }));
    await waitFor(() =>
      expect(given[0]).toMatchObject({
        customerIds: ["bakery"],
        resellerId: "",
        endContracts: true,
      }),
    );
  });

  it("counts what is sold and not made yet", () => {
    const { reseller } = create(ReadResellerResponseSchema, {
      reseller: { projects: 1, waiting: 1, plan: { projects: 2, sells: true } },
    });
    if (!reseller?.plan) throw new Error("no plan");
    expect(resellerNumbers(reseller)[1]).toEqual({
      label: "Projects",
      has: "1 of 2, and 1 one sold and not made yet",
      full: true,
    });
    expect(describeResellerPlan(reseller.plan)).toContain("and they may sell here");
  });
});
