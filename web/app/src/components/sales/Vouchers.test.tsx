// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CreateVoucherRequest,
  ListProductsResponseSchema,
  Period,
  ProductKind,
  ProductService,
  SellerService,
  TldService,
  VoucherKind,
  VoucherService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { dayText } from "../../lib/billing.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { VouchersPage } from "./VouchersPage.tsx";

const on = (y: number, m: number, d: number) => timestampFromMs(Date.UTC(y, m - 1, d));
const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

function show({ canManage = true, some = true } = {}) {
  const calls = { made: [] as CreateVoucherRequest[], stopped: [] as string[] };
  const transport = createRouterTransport(({ service }) => {
    service(ProductService, {
      listProducts: () =>
        create(ListProductsResponseSchema, {
          products: [
            {
              id: "p1",
              name: "Small hosting",
              kind: ProductKind.HOSTING,
              prices: [
                { id: "x1", period: Period.MONTH, amount: euro(500n) },
                { id: "x2", period: Period.YEAR, amount: euro(5000n) },
              ],
            },
            { id: "p2", name: "An hour of work", kind: ProductKind.OTHER },
          ],
        }),
    });
    service(SellerService, {
      readSeller: () => ({ seller: { currency: "EUR" } }),
      listCurrencies: () => ({ currencies: [{ code: "EUR", name: "Euro", decimals: 2 }] }),
    });
    service(TldService, {
      listTlds: () => ({
        tlds: [
          { id: "t1", name: "de", prices: [{ period: Period.YEAR, amount: euro(890n) }] },
          { id: "t2", name: "eu" },
        ],
      }),
    });
    service(VoucherService, {
      listVouchers: () => ({
        vouchers: some
          ? [
              {
                id: "v1",
                code: "WELCOME",
                kind: VoucherKind.PERCENT,
                percent: 2500,
                periods: 3,
                productIds: ["p1"],
                onlyPeriods: [Period.MONTH],
                newOnly: true,
                mostUses: 100,
                uses: 7,
                holdsTo: on(2099, 12, 31),
                note: "For the fair",
              },
              { id: "v2", code: "FRIEND", kind: VoucherKind.AMOUNT, amount: euro(400n) },
              {
                id: "v3",
                code: "OLD",
                kind: VoucherKind.NO_FEE,
                periods: 1,
                uses: 2,
                stoppedAt: on(2027, 1, 2),
              },
            ]
          : [],
      }),
      createVoucher: (req) => {
        calls.made.push(req);
        if (req.voucher?.code === "welcome") {
          throw new ConnectError("there is or was a voucher with this code", Code.AlreadyExists);
        }
        return {};
      },
      stopVoucher: (req) => {
        calls.stopped.push(req.id);
        return {};
      },
    });
  });
  return { calls, ...renderWithApi(<VouchersPage canManage={canManage} />, transport) };
}

async function newVoucher() {
  fireEvent.click(await screen.findByRole("button", { name: "New voucher" }));
  return within(await screen.findByRole("form", { name: "New voucher" }));
}

describe("VouchersPage", () => {
  it("says what each voucher does, and stops one", async () => {
    const { calls, container } = show();
    const list = within(await screen.findByRole("list", { name: "Vouchers" }));
    expect(list.getAllByRole("listitem")).toHaveLength(2);
    expect(
      await list.findByText(
        "25% off. For the first 3 periods. Only for Small hosting. Only if it is paid each month. Only for new customers. Until December 31, 2099.",
      ),
    ).toBeVisible();
    expect(list.getByText("Used 7 times, of 100 · For the fair")).toBeVisible();
    expect(list.getByText("€4.00 off. For as long as they have it.")).toBeVisible();
    fireEvent.click(screen.getByText("Over (1)"));
    const over = within(screen.getByRole("list", { name: "Vouchers that are over" }));
    expect(over.getByText("OLD")).toBeVisible();
    expect(over.queryByRole("button")).toBeNull();
    await expectAccessible(container);
    fireEvent.click(list.getByRole("button", { name: "Stop WELCOME…" }));
    expect(list.getByText(/Who did keeps what it promised/)).toBeVisible();
    fireEvent.click(list.getByRole("button", { name: "Stop WELCOME" }));
    await waitFor(() => expect(calls.stopped).toEqual(["v1"]));
  });

  it("makes one, with its limits", async () => {
    const { calls, container } = show({ some: false });
    expect(await screen.findByText("No vouchers yet")).toBeVisible();
    const form = await newVoucher();
    await expectAccessible(container);
    const make = () => fireEvent.click(screen.getByRole("button", { name: "Make the voucher" }));
    fireEvent.change(form.getByLabelText("Code"), { target: { value: "spring" } });
    make();
    expect(await form.findByText(/^Enter how many percent/)).toBeVisible();
    fireEvent.change(form.getByLabelText("Percent"), { target: { value: "12.5" } });
    fireEvent.click(form.getByLabelText("Some periods"));
    fireEvent.change(form.getByLabelText("How many periods"), { target: { value: "121" } });
    make();
    expect(await form.findByText(/^Enter a number of periods/)).toBeVisible();
    fireEvent.change(form.getByLabelText("How many periods"), { target: { value: "2" } });
    fireEvent.click(form.getByText("Limits and a note"));
    expect(form.queryByLabelText("An hour of work")).toBeNull(); // it has no price
    fireEvent.click(await form.findByLabelText("Small hosting"));
    fireEvent.click(form.getByLabelText("Each year"));
    fireEvent.click(form.getByLabelText("Only for new customers"));
    fireEvent.change(form.getByLabelText("How often it can be used"), { target: { value: "50" } });
    fireEvent.change(form.getByLabelText("Last day"), { target: { value: "2027-05-31" } });
    make();
    await waitFor(() => expect(calls.made).toHaveLength(1));
    const v = calls.made[0]?.voucher;
    expect(v).toMatchObject({
      code: "spring",
      kind: VoucherKind.PERCENT,
      percent: 1250,
      periods: 2,
      productIds: ["p1"],
      onlyPeriods: [Period.YEAR],
      newOnly: true,
      mostUses: 50,
    });
    expect(v?.holdsTo && dayText(timestampDate(v.holdsTo))).toBe("2027-05-31");
  });

  it("makes one over an amount, and says why another cannot be made", async () => {
    const { calls } = show({ some: false });
    const form = await newVoucher();
    fireEvent.change(form.getByLabelText("Code"), { target: { value: "welcome" } });
    fireEvent.click(form.getByLabelText("An amount"));
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "x" } });
    const make = () => fireEvent.click(screen.getByRole("button", { name: "Make the voucher" }));
    make();
    expect(await form.findByText(/^Enter an amount such as/)).toBeVisible();
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "4" } });
    fireEvent.click(form.getByLabelText("As long as they have it"));
    make();
    expect(await form.findByText(/There is or was a voucher/)).toBeVisible();
    expect(calls.made[0]?.voucher).toMatchObject({ amount: euro(400n), periods: 0, percent: 0 });
    fireEvent.click(form.getByLabelText("The fee at the beginning"));
    expect(form.queryByLabelText("The first period")).toBeNull();
    make();
    await waitFor(() => expect(calls.made).toHaveLength(2));
    expect(calls.made[1]?.voucher).toMatchObject({ kind: VoucherKind.NO_FEE, periods: 1 });
  });

  it("makes one for the first year of a domain", async () => {
    const { calls } = show({ some: false });
    const form = await newVoucher();
    fireEvent.change(form.getByLabelText("Code"), { target: { value: "freename" } });
    fireEvent.change(form.getByLabelText("Percent"), { target: { value: "100" } });
    fireEvent.click(await form.findByLabelText("Domains with .de"));
    // It has no price yet.
    expect(form.queryByLabelText("Domains with .eu")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Make the voucher" }));
    await waitFor(() => expect(calls.made[0]?.voucher?.productIds).toEqual(["t1"]));
  });

  it("only shows them to those who may not change them", async () => {
    show({ canManage: false });
    await screen.findByRole("list", { name: "Vouchers" });
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("form")).toBeNull();
  });
});
