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
            { country: "DE", name: "VAT", rate: 1900, holdsFrom: from(2025, 1) },
            { country: "EE", name: "VAT", rate: 2200, holdsFrom: from(2025, 1) },
            { country: "EE", name: "VAT", rate: 2400, holdsFrom: from(2025, 7) },
            { country: "FI", name: "VAT", rate: 2550, holdsFrom: from(2025, 1) },
          ],
        }),
      saveTaxes: (req) => {
        calls.save.push(req);
        settings = {
          status: req.settings?.status ?? 0,
          oneStop: req.settings?.oneStop ?? false,
          note: req.settings?.note ?? "",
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

/** Opens a window with its button, and gives its form. */
async function opened(button: string, form: string) {
  fireEvent.click(await screen.findByRole("button", { name: button }));
  return within(await screen.findByRole("form", { name: form }));
}
const save = () => fireEvent.click(screen.getByRole("button", { name: "Save" }));

describe("TaxesPage", () => {
  it("asks how the seller stands first, with the usual sentence of the country", async () => {
    const calls = none();
    const { container } = renderWithApi(<TaxesPage canManage />, server(calls));
    // Until somebody has said that, there is nothing else to say.
    expect(await screen.findByText("Say how you stand with the tax office")).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Change/ })).toBeNull();
    const form = await opened("Say it", "How you stand with the tax office");
    fireEvent.click(form.getByRole("radio", { name: /I am a small enterprise/ }));
    expect(form.getByLabelText("What your invoices say about it")).toHaveValue(
      "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
    );
    await expectAccessible(container);
    save();
    expect(await screen.findByText("You are a small enterprise, and charge no tax")).toBeVisible();
    expect(calls.save[0]?.settings).toMatchObject({
      status: TaxStatus.SMALL,
      oneStop: false,
      elsewhere: [],
      note: "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
    });
  });

  it("says each rule in a sentence, and changes one without the others", async () => {
    const calls = none();
    const { container } = renderWithApi(<TaxesPage canManage />, server(calls, true));
    const rules = within(await screen.findByRole("list", { name: "How your sales are taxed" }));
    expect(rules.getByText("You charge 19% VAT in Germany")).toBeVisible();
    expect(rules.getByText("You are not in the One-Stop-Shop")).toBeVisible();
    expect(rules.getByText("You are registered in the United Kingdom")).toBeVisible();
    await expectAccessible(container);
    const other = await opened("Change… Other countries", "Where else you are registered");
    const add = other.getByLabelText("One more country");
    fireEvent.change(add, { target: { value: "NO" } });
    fireEvent.change(add, { target: { value: "CH" } });
    fireEvent.click(other.getByRole("button", { name: "Take away Norway" }));
    await expectAccessible(container);
    save();
    expect(
      await rules.findByText("You are registered in Switzerland and the United Kingdom"),
    ).toBeVisible();
    expect(calls.save[0]?.settings).toMatchObject({
      status: TaxStatus.REGISTERED,
      oneStop: false,
      elsewhere: ["CH", "GB"],
    });
    const eu = await opened("Change… In the rest of the EU", "Consumers in the EU");
    fireEvent.click(eu.getByRole("checkbox", { name: "I am in the One-Stop-Shop of the EU" }));
    save();
    expect(await rules.findByText("You are in the One-Stop-Shop")).toBeVisible();
    expect(calls.save[1]?.settings).toMatchObject({ oneStop: true, elsewhere: ["CH", "GB"] });
  });

  it("tries a sale with a click, and with anybody", async () => {
    const calls = none();
    const { container } = renderWithApi(<TaxesPage canManage={false} />, server(calls, true));
    expect(
      await screen.findByText("A private person in France buys something for €10.00."),
    ).toBeVisible();
    expect(await screen.findByText("€5.00")).toBeVisible();
    expect(screen.getByText("20% VAT of France, where they are.")).toBeVisible();
    expect(screen.getByText("€4.17 are yours, and €0.83 the tax office's.")).toBeVisible();
    expect(screen.getByText(/if its VAT number were found good/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("radio", { name: "A firm in France" }));
    expect(await screen.findByText("€4.20")).toBeVisible();
    expect(screen.getByText(/the firm pays it in France itself/)).toBeVisible();
    expect(calls.tries.at(-1)).toMatchObject({ country: "FR", firm: true, proven: true });

    fireEvent.click(screen.getByRole("radio", { name: "Somebody else…" }));
    const form = within(await screen.findByRole("form", { name: "Try a sale" }));
    fireEvent.change(form.getByLabelText("Buyer's country"), { target: { value: "ES" } });
    fireEvent.change(form.getByLabelText("Postcode"), { target: { value: "35001" } });
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "x" } });
    fireEvent.click(form.getByRole("button", { name: "Try it" }));
    expect(form.getByText("Enter an amount such as 5.99.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "5" } });
    fireEvent.click(form.getByRole("button", { name: "Try it" }));
    expect(await form.findByText("20% VAT of Spain, where they are.")).toBeVisible();
    expect(calls.tries.at(-1)).toMatchObject({ country: "ES", postcode: "35001", firm: false });
    // Whoever only reads changes nothing.
    for (const name of [/^Change/, /^Add one/, /^Remove/]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });

  it("adds and removes rates, and lists those that come with it", async () => {
    const calls = none();
    renderWithApi(<TaxesPage canManage />, server(calls, true));
    const own = within(await screen.findByRole("list", { name: "Rates of your own" }));
    expect(own.getByRole("listitem")).toHaveTextContent(
      "Texas, United States: 6.6% Sales tax, from January 1, 2027 on, for consumers only",
    );
    const form = await opened("Add one… Rates of your own", "New rate");
    const add = () => fireEvent.click(screen.getByRole("button", { name: "Add rate" }));
    fireEvent.change(form.getByLabelText("Country"), { target: { value: "DE" } });
    fireEvent.change(form.getByLabelText("Rate in percent"), { target: { value: "much" } });
    add();
    expect(form.getByText("Enter the rate in percent, such as 25.5.")).toBeVisible();
    expect(calls.add).toEqual([]);
    fireEvent.change(form.getByLabelText("Rate in percent"), { target: { value: "20,5" } });
    fireEvent.change(form.getByLabelText("Holds from"), { target: { value: "2027-07-01" } });
    add();
    expect(await form.findByText(/This place has a rate from the same day on/)).toBeVisible();
    const sent = calls.add[0]?.rate;
    expect(sent).toMatchObject({ country: "DE", name: "VAT", rate: 2050, firms: true });
    expect(sent?.holdsFrom && timestampDate(sent.holdsFrom).toISOString()).toMatch(
      /^2027-07-01T00/,
    );
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: /^Remove the rate of Texas/ }));
    await waitFor(() => expect(calls.remove).toEqual(["r1"]));
    expect(
      screen.getByRole("list", { name: "The standard rates of Europe", hidden: true }),
    ).toHaveTextContent("Estonia: 22%, from July 1, 2025 on 24%");
  });
});
