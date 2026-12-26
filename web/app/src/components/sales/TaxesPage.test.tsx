// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AddTaxRateRequest,
  ReadTaxesResponseSchema,
  SaleKind,
  type SaveTaxesRequest,
  TaxCaution,
  TaxService,
  TaxStatus,
  type TryTaxRequest,
  TryTaxResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { TaxesPage } from "./TaxesPage.tsx";

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const from = (year: number, month: number) => timestampFromMs(Date.UTC(year, month - 1, 1));

interface Calls {
  save: SaveTaxesRequest[];
  add: AddTaxRateRequest[];
  remove: string[];
  tries: TryTaxRequest[];
}

function server(calls: Calls, saved = false) {
  let settings = saved
    ? { status: TaxStatus.REGISTERED, elsewhere: ["GB"], updatedAt: from(2027, 1) }
    : undefined;
  return createRouterTransport(({ service }) => {
    service(TaxService, {
      readTaxes: () =>
        create(ReadTaxesResponseSchema, {
          settings: settings ?? {},
          country: "DE",
          inEu: true,
          usualNote: "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
          rates: [
            {
              id: "r1",
              country: "US",
              region: "Texas",
              name: "Sales tax",
              rate: 660,
              holdsFrom: from(2027, 1),
            },
          ],
          known: [
            { country: "EE", name: "VAT", rate: 2200, holdsFrom: from(2025, 1) },
            { country: "EE", name: "VAT", rate: 2400, holdsFrom: from(2025, 7) },
            { country: "FI", name: "VAT", rate: 2550, holdsFrom: from(2025, 1) },
          ],
        }),
      saveTaxes: (req) => {
        calls.save.push(req);
        settings = {
          status: req.settings?.status ?? 0,
          elsewhere: req.settings?.elsewhere ?? [],
          updatedAt: from(2027, 2),
        } as typeof settings;
        return {};
      },
      addTaxRate: (req) => {
        calls.add.push(req);
        throw new ConnectError("this place has a rate from the same day on", Code.AlreadyExists);
      },
      removeTaxRate: (req) => {
        calls.remove.push(req.id);
        return {};
      },
      tryTax: (req) => {
        calls.tries.push(req);
        return create(TryTaxResponseSchema, {
          tax: {
            kind: req.firm ? SaleKind.REVERSE : SaleKind.ABROAD,
            country: req.country,
            name: "VAT",
            rate: req.firm ? 0 : 2000,
            caution: req.firm ? TaxCaution.UNSPECIFIED : TaxCaution.NOT_PROVEN,
          },
          amount: req.firm
            ? { net: euro(420n), tax: euro(0n), gross: euro(420n) }
            : { net: euro(417n), tax: euro(83n), gross: euro(500n) },
        });
      },
    });
  });
}

const none = (): Calls => ({ save: [], add: [], remove: [], tries: [] });

describe("TaxesPage", () => {
  it("asks how the seller stands, with the usual sentence of the country", async () => {
    const calls = none();
    const { container } = renderWithApi(<TaxesPage canManage />, server(calls));
    const form = within(await screen.findByRole("form", { name: "You and the tax office" }));
    expect(form.getByText(/Nobody said this yet/)).toBeVisible();
    fireEvent.click(form.getByRole("radio", { name: /I am a small enterprise/ }));
    expect(form.getByLabelText("What your invoices say about it")).toHaveValue(
      "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
    );
    const add = form.getByLabelText("Other countries where you are registered");
    fireEvent.change(add, { target: { value: "NO" } });
    fireEvent.change(add, { target: { value: "CH" } });
    fireEvent.click(form.getByRole("button", { name: "Take Norway away" }));
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeVisible();
    expect(calls.save[0]?.settings).toMatchObject({
      status: TaxStatus.SMALL,
      oneStop: false,
      elsewhere: ["CH"],
      note: "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
    });
  });

  it("tries a sale, and says who gets what", async () => {
    const calls = none();
    renderWithApi(<TaxesPage canManage={false} />, server(calls, true));
    const form = within(await screen.findByRole("form", { name: "Try a sale" }));
    fireEvent.change(form.getByLabelText("Buyer's country"), { target: { value: "FR" } });
    fireEvent.click(form.getByRole("button", { name: "Try it" }));
    expect(await form.findByText("They pay €5.00.")).toBeVisible();
    expect(form.getByText(/20% VAT of France, where they are\. €4\.17 are yours/)).toBeVisible();
    expect(form.getByText(/if its VAT number were found good/)).toBeVisible();
    fireEvent.click(form.getByLabelText("The buyer is a firm"));
    fireEvent.click(form.getByRole("button", { name: "Try it" }));
    expect(await form.findByText("They pay €4.20.")).toBeVisible();
    expect(form.getByText(/the firm pays it in France itself/)).toBeVisible();
    expect(calls.tries[1]).toMatchObject({ country: "FR", firm: true, proven: true });
    // Whoever only reads changes nothing.
    for (const name of ["Save", "Add rate", /^Remove/]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });

  it("adds and removes rates, and lists those that come with it", async () => {
    const calls = none();
    renderWithApi(<TaxesPage canManage />, server(calls, true));
    const own = within(await screen.findByRole("list", { name: "Your own rates" }));
    expect(own.getByRole("listitem")).toHaveTextContent(
      "Texas, United States: 6.6% Sales tax, from January 1, 2027 on, for consumers only",
    );
    const form = within(screen.getByRole("form", { name: "New rate" }));
    fireEvent.change(form.getByLabelText("Country"), { target: { value: "DE" } });
    fireEvent.change(form.getByLabelText("Rate in percent"), { target: { value: "much" } });
    fireEvent.click(form.getByRole("button", { name: "Add rate" }));
    expect(form.getByText("Enter the rate in percent, such as 25.5.")).toBeVisible();
    expect(calls.add).toEqual([]);
    fireEvent.change(form.getByLabelText("Rate in percent"), { target: { value: "20,5" } });
    fireEvent.change(form.getByLabelText("Holds from"), { target: { value: "2027-07-01" } });
    fireEvent.click(form.getByRole("button", { name: "Add rate" }));
    expect(await form.findByText(/This place has a rate from the same day on/)).toBeVisible();
    const sent = calls.add[0]?.rate;
    expect(sent).toMatchObject({ country: "DE", name: "VAT", rate: 2050, firms: true });
    expect(sent?.holdsFrom && timestampDate(sent.holdsFrom).toISOString()).toMatch(
      /^2027-07-01T00/,
    );
    fireEvent.click(screen.getByRole("button", { name: /^Remove the rate of Texas/ }));
    await waitFor(() => expect(calls.remove).toEqual(["r1"]));
    expect(
      screen.getByRole("list", { name: "The standard rates of Europe", hidden: true }),
    ).toHaveTextContent("Estonia: 22%, from July 1, 2025 on 24%");
  });
});
