// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  EndingRule,
  ListRightsResponseSchema,
  MoneySchema,
  Period,
  ProductKind,
  ReadEndingResponseSchema,
  type RightSchema,
  SubscriptionSchema,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { canChange } from "./ChangeIt.tsx";
import { EndingSentences } from "./EndIt.tsx";
import { WithdrawIt } from "./WithdrawIt.tsx";

const none = createRouterTransport(() => {});
const euro = (units: bigint) => create(MoneySchema, { units, currency: "EUR", decimals: 2 });

async function withdraws(
  right: MessageInitShape<typeof RightSchema>,
  whose: "yours" | "theirs" = "yours",
) {
  const view = renderWithApi(
    <WithdrawIt
      customerId="c1"
      subscription={create(SubscriptionSchema, { id: "s1", productName: "Domain tulips.de" })}
      rights={create(ListRightsResponseSchema, {
        rights: [{ subscriptionId: "s1", back: euro(883n), kept: euro(7n), ...right }],
      })}
      whose={whose}
    />,
    none,
  );
  fireEvent.click(await screen.findByRole("button", { name: /^Withdraw…/ }));
  const box = screen.getByRole("region", { name: "Withdraw from Domain tulips.de" });
  await expectAccessible(view.container);
  const text = box.textContent ?? "";
  const link = screen.queryByRole("link", { name: "Domains" });
  view.unmount();
  return { text, link };
}

describe("a domain whose contract ends", () => {
  it("goes back to its registry a day after a withdrawal", async () => {
    const mine = await withdraws({ domainName: "tulips.de" });
    expect(mine.text).toContain("The domain tulips.de goes back to its registry a day later.");
    expect(mine.text).toContain("If you want to keep it, you have to get the code within that day");
    expect(mine.text).toContain("€0.07 is for the days until today, on which you had it.");
    expect(mine.link).toHaveAttribute("href", "/panel/domains");
    const theirs = await withdraws({ domainName: "tulips.de" }, "theirs");
    expect(theirs.text).toContain("If they want to keep it, they have to get the code");
    expect(theirs.link).toBeNull();
    const taken = await withdraws({ domainName: "tulips.de", domainTaken: true });
    expect(taken.text).toContain("You have the code to move the domain tulips.de. It stays");
    expect(taken.text).not.toContain("a day later");
  });

  it("stays theirs if they had it before", async () => {
    const mine = await withdraws({ domainName: "tulips.de", domainStays: true });
    expect(mine.text).toContain("The domain tulips.de stays yours: you had it before.");
    expect(mine.text).not.toContain("goes back to its registry");
    expect(mine.link).toHaveAttribute("href", "/panel/domains");
    const theirs = await withdraws({ domainName: "tulips.de", domainStays: true }, "theirs");
    expect(theirs.text).toContain("stays theirs: they had it before.");
    expect(theirs.text).toContain("The code for that is under Domains in their panel.");
  });

  it("stays if only the hosting is withdrawn from, and had a price for coming back", async () => {
    const hosting = await withdraws({ keepsDomain: "tulips.de" });
    expect(hosting.text).toContain("The domain tulips.de goes on: it is a contract of its own");
    expect(hosting.text).not.toContain("registry");
    const back = await withdraws({ domainName: "tulips.de", keptForBack: true });
    expect(back.text).toContain(
      "€0.07 is for getting the domain back, and for the days until today.",
    );
  });

  it("has nothing to choose in its place", () => {
    const of = (kind: ProductKind, more = {}) =>
      canChange(create(SubscriptionSchema, { kind, price: { period: Period.YEAR }, ...more }));
    expect(of(ProductKind.HOSTING)).toBe(true);
    expect(of(ProductKind.DOMAIN)).toBe(false);
    expect(of(ProductKind.HOSTING, { endsOn: timestampFromMs(0) })).toBe(false);
  });

  it("stays registered until its day", async () => {
    const ending = create(ReadEndingResponseSchema, {
      endsOn: timestampFromMs(Date.UTC(2028, 0, 3)),
      rule: EndingRule.PERIOD,
      domainName: "tulips.de",
      domainUntil: timestampFromMs(Date.UTC(2028, 0, 4)),
    });
    const { container, unmount } = renderWithApi(
      <EndingSentences ending={ending} whose="yours" />,
      none,
    );
    expect(
      await screen.findByText(/stays registered until January 4, 2028, and is not/),
    ).toBeVisible();
    expect(container).toHaveTextContent("you have to move it to another provider before that");
    expect(screen.getByRole("link", { name: "Domains" })).toHaveAttribute("href", "/panel/domains");
    unmount();
    renderWithApi(<EndingSentences ending={ending} whose="theirs" />, none);
    expect(await screen.findByText(/Its code is under Domains in their panel/)).toBeVisible();
  });
});
