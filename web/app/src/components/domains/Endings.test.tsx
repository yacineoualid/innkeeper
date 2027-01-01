// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  Period,
  type ProposePricesRequest,
  RegistrarKind,
  RegistrarSchema,
  Rounding,
  SellerService,
  type SetTldPricesRequest,
  type TldSchema,
  TldService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Endings } from "./Endings.tsx";

const eur = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const usd = (units: bigint) => ({ units, currency: "USD", decimals: 2 });
const yearly = (units: bigint) => ({
  id: `p${units}`,
  period: Period.YEAR,
  amount: eur(units),
  taxIncluded: true,
});

const registrars = [
  create(RegistrarSchema, { id: "r1", kind: RegistrarKind.OPENPROVIDER }),
  create(RegistrarSchema, { id: "r2", kind: RegistrarKind.OPENSRS }),
];

type Fields = Omit<MessageInitShape<typeof TldSchema>, "$typeName" | "$unknown">;

const com: Fields = {
  id: "com",
  name: "com",
  registrarId: "r2",
  costs: { register: usd(977n), renew: usd(1052n), move: usd(977n), yearHere: eur(841n) },
  signs: true,
};
const de: Fields = {
  id: "de",
  name: "de",
  registrarId: "r1",
  onSale: true,
  domains: 3,
  prices: [yearly(400n)],
  costs: { register: eur(410n), renew: eur(410n), restore: eur(2500n), yearHere: eur(410n) },
  left: eur(-74n),
  restoreDays: 30,
};

function page(tlds: Fields[], canManage = true, nameServers = true) {
  let all = tlds;
  const calls = {
    priced: [] as SetTldPricesRequest[],
    proposed: [] as ProposePricesRequest[],
    sold: [] as string[],
    sorted: [] as string[],
  };
  const transport = createRouterTransport(({ service }) => {
    service(SellerService, {
      listCurrencies: () => ({
        currencies: [
          { code: "EUR", name: "Euro", decimals: 2 },
          { code: "USD", name: "US dollar", decimals: 2 },
        ],
      }),
    });
    service(TldService, {
      listTlds: () => ({
        tlds: all,
        currency: "EUR",
        rule: { percent: 30, rounding: Rounding.ROUNDING_90, taxIncluded: true },
        nameServers,
      }),
      addTlds: (req) => {
        all = [...all, { id: "eu", name: "eu", registrarId: "r1" }];
        return {
          added: ["eu"],
          refused: req.names.includes("uk") ? [{ name: "uk", why: "Later." }] : [],
        };
      },
      proposePrices: (req) => {
        calls.proposed.push(req);
        return {
          proposals: [
            { tldId: "com", year: eur(1390n) },
            { tldId: "de", year: eur(690n), back: eur(4590n) },
          ],
        };
      },
      setTldPrices: (req) => {
        calls.priced.push(req);
        all = all.map((t) => {
          const p = req.prices.find((x) => x.tldId === t.id);
          return p?.year ? { ...t, prices: [yearly(p.year.units)] } : t;
        });
        return {};
      },
      sellTlds: (req) => {
        if (req.onSale && all.some((t) => req.ids.includes(t.id ?? "") && !t.prices)) {
          throw new ConnectError(".com cannot be sold: it has no price", Code.FailedPrecondition);
        }
        calls.sold.push(`${req.ids} ${req.onSale}`);
        all = all.map((t) => (req.ids.includes(t.id ?? "") ? { ...t, onSale: req.onSale } : t));
        return {};
      },
      sortTlds: (req) => {
        calls.sorted = req.ids;
        return {};
      },
    });
  });
  const view = renderWithApi(<Endings registrars={registrars} canManage={canManage} />, transport);
  return { calls, ...view };
}

describe("the endings of domains", () => {
  it("adds some, and says why others are not added", async () => {
    const { container } = page([]);
    expect(await screen.findByText("No endings yet")).toBeVisible();
    const form = screen.getByRole("form", { name: "Add endings" });
    fireEvent.click(within(form).getByRole("button", { name: "Add" }));
    expect(await within(form).findByText("Enter an ending, such as .com.")).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Add endings"), { target: { value: ".eu uk" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Added: .eu. Now they need a price.")).toBeVisible();
    expect(screen.getByText("Not added")).toBeVisible();
    expect(await screen.findByLabelText("Price of .eu for a year")).toBeVisible();
    await expectAccessible(container);
  });

  it("shows what is left, and what is lost", async () => {
    const { container } = page([com, { ...de }, { ...de, id: "eu", name: "eu", left: eur(120n) }]);
    const list = await screen.findByRole("list", { name: "Endings" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("OpenSRS takes $10.52 (€8.41) for a year");
    expect(items[1]).toHaveTextContent("Openprovider takes €4.10 for a year");
    expect(items[1]).toHaveTextContent("You lose €0.74 with each");
    expect(items[1]).toHaveTextContent("3 domains");
    expect(items[2]).toHaveTextContent("€1.20 is left for you, without the tax");
    await expectAccessible(container);
  });

  it("proposes prices, and changes them only when they are saved", async () => {
    const { calls } = page([com, de]);
    const propose = await screen.findByRole("form", { name: "Propose prices" });
    expect(screen.getByRole("button", { name: "Save the prices" })).toBeDisabled();
    fireEvent.change(within(propose).getByLabelText("On top, in percent"), {
      target: { value: "1.5" },
    });
    fireEvent.click(within(propose).getByRole("button", { name: "Propose prices" }));
    expect(await within(propose).findByText(/whole number of percent/)).toBeVisible();
    fireEvent.change(within(propose).getByLabelText("On top, in percent"), {
      target: { value: "40" },
    });
    fireEvent.click(within(propose).getByRole("button", { name: "Propose prices" }));
    expect(await screen.findByText(/2 prices are proposed below/)).toBeVisible();
    expect(screen.getByLabelText("Price of .com for a year")).toHaveValue("13.90");
    expect(screen.getByLabelText("To get a .de back")).toHaveValue("45.90");
    expect(calls.proposed[0]).toMatchObject({ currency: "EUR", rule: { percent: 40 } });
    expect(calls.priced).toEqual([]);
    fireEvent.change(screen.getByLabelText("Price of .com for a year"), {
      target: { value: "14,50" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save the prices" }));
    await waitFor(() => expect(calls.priced).toHaveLength(1));
    expect(calls.priced[0]).toMatchObject({
      currency: "EUR",
      taxIncluded: true,
      prices: [
        { tldId: "com", year: { units: 1450n } },
        { tldId: "de", year: { units: 690n }, back: { units: 4590n } },
      ],
    });
    // Now that it has a price, it can be put on sale with the others.
    fireEvent.click(await screen.findByRole("button", { name: "Put 1 on sale" }));
    await waitFor(() => expect(calls.sold).toEqual(["com true"]));
  });

  it("says why one cannot be sold, and sorts them", async () => {
    const { calls } = page([com, de]);
    const list = await screen.findByRole("list", { name: "Endings" });
    fireEvent.click(within(list).getAllByRole("switch", { name: "On sale" })[0] as HTMLElement);
    expect(await screen.findByText(/it has no price/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Move .com up" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Move .com down" }));
    await waitFor(() => expect(calls.sorted).toEqual(["de", "com"]));
  });

  it("says that no domain can lead here without name servers", async () => {
    const view = page([de], true, false);
    expect(await screen.findByText("This installation has no name servers")).toBeVisible();
    expect(screen.getByRole("link", { name: /in the settings$/ })).toHaveAttribute(
      "href",
      "/console/settings#installation",
    );
    view.unmount();
    page([de]);
    expect(await screen.findByRole("list", { name: "Endings" })).toBeVisible();
    expect(screen.queryByText("This installation has no name servers")).toBeNull();
  });

  it("only shows the prices to those who may not change them", async () => {
    page([de], false);
    expect(await screen.findByText("4.00 EUR a year")).toBeVisible();
    expect(screen.getByText("On sale")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
  });
});
