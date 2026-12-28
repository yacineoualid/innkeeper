// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  ConsentKind,
  ListGoodsResponseSchema,
  type OrderAgainRequest,
  OwnDomainService,
  OwnDomainState,
  type QuoteAgainRequest,
  QuoteAgainResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { HaveBack } from "./HaveBack.tsx";

const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

function server(
  language: string,
  more: { open?: boolean; problem?: string; refuse?: ConnectError } = {},
) {
  const calls = { asked: [] as QuoteAgainRequest[], ordered: [] as OrderAgainRequest[] };
  const transport = createRouterTransport(({ service }) => {
    service(OwnDomainService, {
      readOwnDomain: () => ({
        domain: { id: "d1", name: "tulips.com", state: OwnDomainState.OUT },
      }),
    });
    service(AgainService, {
      listGoods: () =>
        create(ListGoodsResponseSchema, {
          shop: { host: "Ada Hosting", open: more.open ?? true, language, country: "DE" },
          problem: more.problem,
        }),
      quoteAgain: (req) => {
        calls.asked.push(req);
        if (more.refuse) throw more.refuse;
        return create(QuoteAgainResponseSchema, {
          quote: {
            button: "Order and pay",
            facts: ["Domain tulips.com", "Once, for getting it back: €99.00."],
            consents: [{ kind: ConsentKind.DOMAIN, text: "As the holder I agree." }],
            gross: euros(11590n),
            tax: euros(1851n),
          },
        });
      },
      orderAgain: (req) => {
        calls.ordered.push(req);
        return { token: "t".repeat(32), number: "B7K2-9QXM", invoiceId: "i1", paying: true };
      },
    });
  });
  return { calls, transport };
}

const show = (s: ReturnType<typeof server>) =>
  renderWithApi(<HaveBack customerId="c1" domainId="d1" pause={0} />, s.transport);

describe("having a domain back", () => {
  it("costs what the control plane says, and is ordered for that", async () => {
    const s = server("en");
    const { container } = show(s);
    expect(await screen.findByRole("heading", { name: "Have tulips.com back" })).toBeVisible();
    expect(await screen.findByText("Once, for getting it back: €99.00.")).toBeVisible();
    expect(screen.getByText(/^It ran out\. The registry keeps it for you/)).toBeVisible();
    expect(s.calls.asked).toHaveLength(1);
    expect(s.calls.asked[0]).toMatchObject({
      customerId: "c1",
      priceId: "",
      wish: { backId: "d1" },
    });
    await expectAccessible(container);
    const order = screen.getByRole("button", { name: "Order and pay" });
    fireEvent.click(order);
    expect(screen.getByText(/^Something is missing/)).toBeVisible();
    expect(s.calls.ordered).toHaveLength(0);
    fireEvent.click(screen.getByRole("checkbox", { name: /^As the holder/ }));
    fireEvent.click(order);
    expect(await screen.findByText("Thank you for your order")).toBeVisible();
    expect(s.calls.ordered).toHaveLength(1);
    expect(s.calls.ordered[0]).toMatchObject({
      customerId: "c1",
      priceId: "",
      gross: { units: 11590n },
      facts: ["Domain tulips.com", "Once, for getting it back: €99.00."],
      consents: [{ kind: ConsentKind.DOMAIN }],
      wish: { backId: "d1", name: "" },
    });
    expect(screen.getByRole("button", { name: "Back to the domain" })).toBeVisible();
    expect(screen.queryByText(/^It ran out/)).toBeNull();
  });

  it("speaks German, and says why it is not possible", async () => {
    const why = new ConnectError("tulips.com ist nicht ausgelaufen", Code.FailedPrecondition);
    const view = show(server("de", { refuse: why }));
    expect(await screen.findByRole("heading", { name: "tulips.com zurückholen" })).toBeVisible();
    expect(
      await screen.findByText(/^Tulips\.com ist nicht ausgelaufen|^tulips\.com ist/),
    ).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    view.unmount();
    const owes = show(server("en", { problem: "pay your bills first" }));
    expect(await screen.findByText("Pay your bills first.")).toBeVisible();
    expect(screen.queryByText(/^It ran out/)).toBeNull();
    owes.unmount();
    show(server("en", { open: false }));
    expect(await screen.findByText("There is nothing on sale now.")).toBeVisible();
  });
});
