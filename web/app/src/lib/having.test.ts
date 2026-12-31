// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Period, ProductKind, SaleKind, SubscriptionSchema } from "@innkeeper/api";
import { expect, it } from "vitest";
import { hasText, priceParts, untilText } from "./having.ts";

const of = (kind: ProductKind, renews = true) => create(SubscriptionSchema, { kind, renews });
const { HOSTING, DOMAIN, EXTRA, RESELLING, OTHER } = ProductKind;
const euro = (cents: bigint) => ({ units: cents, currency: "EUR", decimals: 2 });

it("says all that somebody has in a sentence", () => {
  const on = " All of it goes on by itself until you end it.";
  expect(hasText([])).toBe("");
  expect(hasText([of(HOSTING)])).toBe(`A plan.${on}`);
  expect(hasText([of(HOSTING), of(DOMAIN), of(DOMAIN)])).toBe(`A plan and two domains.${on}`);
  expect(hasText([of(HOSTING), of(HOSTING), of(EXTRA), of(RESELLING), of(OTHER)])).toBe(
    `Two plans, an extra, a place as a reseller and something else.${on}`,
  );
  // Something of it does not go on.
  expect(hasText([of(HOSTING), of(OTHER, false)])).toBe("A plan and something else.");
});

it("says what it costs, and for how long that is", () => {
  const price = { amount: euro(1000n), period: Period.MONTH };
  expect(priceParts(create(SubscriptionSchema, {}))).toBeUndefined();
  expect(priceParts(create(SubscriptionSchema, { price }))).toEqual({
    amount: "€10.00",
    after: "a month",
    tax: "",
  });
  expect(priceParts(create(SubscriptionSchema, { price, agreed: euro(0n) }))).toEqual({
    amount: "Free",
    after: "a month",
    tax: "",
  });
  const pays = { gross: euro(1190n), tax: euro(190n) };
  expect(priceParts(create(SubscriptionSchema, { price, pays }))?.amount).toBe("€11.90");
  const tax = { kind: SaleKind.HOME, name: "VAT", rate: 1900 };
  expect(priceParts(create(SubscriptionSchema, { price, pays, tax }))?.tax).toBe("with €1.90 VAT");
  const none = { gross: euro(1000n) };
  expect(priceParts(create(SubscriptionSchema, { price, pays: none, tax }))?.tax).toBe(
    "without tax",
  );
  expect(
    priceParts(create(SubscriptionSchema, { price, pays, tax: { kind: SaleKind.ASKED } }))?.after,
  ).toBe("a month, plus tax");
});

it("says until when it is theirs", () => {
  const at = (year: number) => timestampFromMs(Date.UTC(year, 2, 14));
  expect(untilText(create(SubscriptionSchema, {}))).toBe("");
  expect(untilText(create(SubscriptionSchema, { billedTo: at(2050) }))).toMatch(/^Until .*2050$/);
  expect(untilText(create(SubscriptionSchema, { billedTo: at(2050), endsOn: at(2049) }))).toMatch(
    /^Ends on .*2049$/,
  );
  expect(untilText(create(SubscriptionSchema, { endsOn: at(2049), becomes: "Small" }))).toMatch(
    /, and then Small$/,
  );
});
