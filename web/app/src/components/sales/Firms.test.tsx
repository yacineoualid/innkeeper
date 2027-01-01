// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  Code,
  ConnectError,
  type ConnectRouter,
  createClient,
  createRouterTransport,
} from "@connectrpc/connect";
import {
  AddSellerResponseSchema,
  BooksService,
  BrandService,
  CustomerSchema,
  GetInstallationResponseSchema,
  InvoiceService,
  LateService,
  ListBrandsResponseSchema,
  ListCurrenciesResponseSchema,
  ListInvoicesResponseSchema,
  ListSellersResponseSchema,
  PaymentService,
  ProductService,
  ReadAccountResponseSchema,
  ReadSellerResponseSchema,
  SellerService,
  SetupService,
  Shelf,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { namingFirm, useSellsDomains } from "../../lib/firm.tsx";
import { CustomerAccount } from "../billing/CustomerAccount.tsx";
import { CustomerBrand } from "../brands/CustomerBrand.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { SalesPage } from "./SalesPage.tsx";

const brands = [
  { id: "b1", first: true, name: "Red Hosting", host: "panel.red.example" },
  { id: "b2", name: "Blue Hosting", host: "panel.blue.example" },
  { id: "b3", name: "Rosa", host: "panel.rosa.example", resellerId: "r" },
];

/** Two firms, or one, and what was asked of the server: each call with the firm that it named. */
function server(several = true) {
  const asked: string[] = [];
  const red = { id: "red", name: "Red Hosting", first: true, brands: [{ id: "b1" }] };
  const blue = { id: "blue", name: "Blue Hosting", brands: [{ id: "b2" }] };
  let firms = several ? [red, blue] : [red];
  const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
  const transport = createRouterTransport(({ service }: ConnectRouter) => {
    signedIn(service, { role: "owner", permissions: ["billing.read", "sales.manage"] });
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["commerce"] }),
    });
    service(SellerService, {
      listSellers: () => create(ListSellersResponseSchema, { sellers: firms }),
      readSeller: (r) => {
        asked.push(`readSeller ${r.sellerId}`);
        const legalName = r.sellerId === "blue" ? "Blue Ltd" : "Red GmbH";
        return create(ReadSellerResponseSchema, { seller: { id: r.sellerId || "red", legalName } });
      },
      saveSeller: (r) => {
        asked.push(`saveSeller ${r.sellerId} ${r.seller?.legalName}`);
        return { seller: r.seller };
      },
      listCurrencies: () =>
        create(ListCurrenciesResponseSchema, {
          currencies: [{ code: "EUR", name: "Euro", decimals: 2 }],
        }),
      addSeller: (r) => {
        asked.push(`addSeller ${r.seller?.legalName} at ${r.brandId}`);
        if (r.seller?.legalName === "")
          throw new ConnectError("enter a name", Code.InvalidArgument);
        firms = [red, blue];
        return create(AddSellerResponseSchema, { seller: { id: "blue" } });
      },
      giveBrand: (r) => {
        asked.push(`giveBrand ${r.brandId} to ${r.sellerId}`);
        throw new ConnectError("Anna still has a product.", Code.FailedPrecondition);
      },
    });
    service(BrandService, { listBrands: () => create(ListBrandsResponseSchema, { brands }) });
    service(ProductService, {
      listProducts: (r) => {
        asked.push(`listProducts ${r.sellerId}`);
        const name = r.sellerId === "blue" ? "Blue product" : "Red product";
        return { products: [{ id: name, name, shelf: Shelf.ON_SALE }] };
      },
    });
    service(LateService, {
      listLate: (r) => {
        asked.push(`listLate ${r.customerId} ${r.sellerId}`);
        return {};
      },
    });
    service(BooksService, {
      // biome-ignore lint/correctness/useYield: only what it is asked for counts
      async *exportBooks(r) {
        asked.push(`exportBooks ${r.sellerId}`);
      },
    });
    service(PaymentService, {
      readAccount: (r) => {
        asked.push(`readAccount ${r.sellerId}`);
        const before = [{ owed: euros(0n), overdue: euros(0n), credit: euros(2650n) }];
        return create(ReadAccountResponseSchema, {
          balances:
            r.sellerId === "red"
              ? before
              : [{ owed: euros(1000n), overdue: euros(0n), credit: euros(0n) }],
          others:
            r.sellerId === "red"
              ? []
              : [{ sellerId: "red", sellerName: "Red Hosting", balances: before }],
        });
      },
    });
    service(InvoiceService, {
      listInvoices: () =>
        create(ListInvoicesResponseSchema, {
          invoices: ["blue", "red"].map((id) => ({
            id,
            number: "INV-1",
            sellerId: id,
            sellerName: id === "blue" ? "Blue Hosting" : "Red Hosting",
            gross: euros(100n),
          })),
        }),
    });
  });
  return { transport, asked };
}

const page = (section?: string, firm?: string) => (
  <StepUpProvider>
    <SalesPage section={section} firmInAddress={firm} canManage />
  </StepUpProvider>
);

function Sells() {
  return <p>{useSellsDomains(true) ? "It sells domains" : "It sells none"}</p>;
}

/** Chooses another firm beside the tabs. */
async function choose(name: string) {
  fireEvent.keyDown(await screen.findByRole("button", { name: /^Sales of/ }), { key: "Enter" });
  fireEvent.click(await screen.findByRole("menuitemradio", { name }));
}

describe("several firms", () => {
  beforeEach(() => sessionStorage.clear());

  it("says nothing of firms as long as there is one", async () => {
    const { transport, asked } = server(false);
    renderWithApi(page(), transport);
    expect(await screen.findByText("Red product")).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Sales of/ })).toBeNull();
    expect(asked).toContain("listProducts ");
  });

  it("tells the menu whether the chosen one sells domains", async () => {
    const { transport } = server();
    renderWithApi(
      <>
        <Sells />
        {page()}
      </>,
      transport,
    );
    expect(await screen.findByText("It sells domains")).toBeVisible();
    await choose("Blue Hosting");
    // Only the first one does.
    expect(await screen.findByText("It sells none")).toBeVisible();
  });

  it("shows one firm at a time, and keeps which", async () => {
    const { transport, asked } = server();
    const { container, unmount } = renderWithApi(page(), transport);
    await choose("Blue Hosting");
    expect(await screen.findByText("Blue product")).toBeVisible();
    expect(screen.queryByText("Red product")).toBeNull();
    expect(asked).toContain("listProducts blue");
    await expectAccessible(container);
    unmount();

    // The next page is about the same one, from its first call on.
    asked.length = 0;
    const next = renderWithApi(page("seller"), transport);
    expect(await screen.findByDisplayValue("Blue Ltd")).toBeVisible();
    expect(asked.filter((a) => a.startsWith("readSeller"))).toEqual(["readSeller blue"]);
    next.unmount();

    // Another tab has none, and an email leads to the pages of one.
    sessionStorage.clear();
    asked.length = 0;
    renderWithApi(page(undefined, "blue"), transport);
    expect(await screen.findByText("Blue product")).toBeVisible();
    expect(asked.filter((a) => !a.endsWith(" blue"))).toEqual([]);
  });

  it("says who sells domains if somebody looks for them at another firm", async () => {
    renderWithApi(page("domains", "blue"), server().transport);
    expect(await screen.findByText(/sold by Red Hosting alone/)).toBeVisible();
  });

  it("adds a firm with its brand, and goes to its pages", async () => {
    const { transport, asked } = server(false);
    const { container } = renderWithApi(page("seller"), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Add another firm…" }));
    const form = await screen.findByRole("form", { name: "Another firm" });
    const at = within(form).getByLabelText("The brand at which it sells");
    // Not the first one, and not that of a reseller.
    expect(within(at).getAllByRole("option")).toHaveLength(2);
    await expectAccessible(container);
    fireEvent.click(within(form).getByRole("button", { name: "Add this firm" }));
    expect(await within(form).findByText("Enter a name.")).toBeVisible();
    fireEvent.change(within(form).getByLabelText(/^Legal name/), { target: { value: "Blue Ltd" } });
    fireEvent.change(at, { target: { value: "b2" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add this firm" }));
    await waitFor(() => expect(asked).toContain("addSeller Blue Ltd at b2"));
    expect(await screen.findByRole("button", { name: "Sales of Blue Hosting" })).toBeVisible();
    await waitFor(() => expect(asked).toContain("readSeller blue"));
  });

  it("says why a brand cannot go to another firm yet", async () => {
    const { transport, asked } = server();
    renderWithApi(page("seller"), transport);
    const list = await screen.findByRole("list", { name: "Who sells where" });
    expect(list).toHaveTextContent("Blue Hosting sells at panel.blue.example");
    fireEvent.click(screen.getByRole("button", { name: "Another firm for Blue Hosting…" }));
    const form = await screen.findByRole("form", { name: "Who sells at Blue Hosting" });
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "red" } });
    fireEvent.click(within(form).getByRole("button", { name: "Change who sells" }));
    expect(await within(form).findByText("Anna still has a product.")).toBeVisible();
    expect(asked).toContain("giveBrand b2 to red");
  });

  it("names the firm in each call that can name one, and nowhere else", async () => {
    const { transport, asked } = server();
    const blue = namingFirm(transport, "blue");
    // What was read is kept by the transport, so that it has to be the same one.
    expect(namingFirm(transport, "blue")).toBe(blue);
    expect(namingFirm(transport, "red")).not.toBe(blue);
    await createClient(LateService, blue).listLate({ customerId: "anna" });
    await createClient(LateService, blue).listLate({ sellerId: "red" });
    for await (const _ of createClient(BooksService, blue).exportBooks({}));
    await createClient(BrandService, blue).listBrands({});
    expect(asked).toEqual(["listLate anna blue", "listLate  red", "exportBooks blue"]);
  });

  it("has what is left with the firm from which somebody bought before", async () => {
    const { transport, asked } = server();
    const customer = create(CustomerSchema, { id: "anna", name: "Anna", sellerId: "blue" });
    const { container } = renderWithApi(
      <StepUpProvider>
        <CustomerAccount customer={customer} />
      </StepUpProvider>,
      transport,
    );
    expect((await screen.findAllByText(/^They owe/))[0]).toHaveTextContent("€10.00");
    const bills = await screen.findByRole("list", { name: "Bills" });
    expect(bills).toHaveTextContent(/Blue Hosting.*Red Hosting/);
    await expectAccessible(container);
    fireEvent.click(await screen.findByRole("button", { name: "Look at that account" }));
    expect(await screen.findByRole("button", { name: "Pay credit out…" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "New bill…" })).toBeNull();
    expect(asked).toEqual(["readAccount ", "readAccount red"]);
    fireEvent.click(screen.getByRole("button", { name: "Back to their account now" }));
    expect(await screen.findByRole("button", { name: "New bill…" })).toBeVisible();
  });

  it("says what a customer leaves behind who goes to another firm", async () => {
    const customer = create(CustomerSchema, { id: "anna", name: "Anna", brandId: "b1" });
    renderWithApi(
      <StepUpProvider>
        <CustomerBrand customer={customer} canManage onChange={async () => {}} />
      </StepUpProvider>,
      server().transport,
    );
    expect(await screen.findByText(/and buys from Red Hosting\.$/)).toBeVisible();
    fireEvent.change(screen.getByLabelText("Give them another"), { target: { value: "b2" } });
    expect(await screen.findByText("They buy from Blue Hosting there")).toBeVisible();
  });
});
