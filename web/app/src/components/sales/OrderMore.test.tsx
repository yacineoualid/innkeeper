// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  ConsentKind,
  ListGoodsResponseSchema,
  type OrderAgainRequest,
  Period,
  type QuoteAgainRequest,
  QuoteAgainResponseSchema,
  SiteBegins,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OrderMore } from "./OrderMore.tsx";

const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

const shop: MessageInitShape<typeof ListGoodsResponseSchema>["shop"] = {
  host: "Ada Hosting",
  open: true,
  language: "de",
  goods: [
    {
      productId: "p1",
      name: "Kleines Hosting",
      description: "Für eine Website.",
      site: true,
      wordPress: true,
      offers: [
        { priceId: "month", period: Period.MONTH, each: euros(650n), fee: euros(900n) },
        { priceId: "year", period: Period.YEAR, each: euros(6500n) },
      ],
    },
    {
      productId: "p2",
      name: "Eine Stunde Hilfe",
      offers: [{ priceId: "hour", period: Period.ONCE, each: euros(9000n) }],
    },
  ],
};

function server({
  goods = { shop },
  way = true,
  refuse = [],
}: {
  goods?: MessageInitShape<typeof ListGoodsResponseSchema>;
  way?: boolean;
  refuse?: ConnectError[];
} = {}) {
  const asked: QuoteAgainRequest[] = [];
  const ordered: OrderAgainRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AgainService, {
      listGoods: () => create(ListGoodsResponseSchema, goods),
      quoteAgain: (req) => {
        asked.push(req);
        return create(QuoteAgainResponseSchema, {
          quote: {
            button: "Zahlungspflichtig bestellen",
            facts: [`Preis: ${req.priceId}`, "Es verlängert sich von selbst."],
            consents: [
              { kind: ConsentKind.BEGIN, text: "Ich verlange, dass Sie sofort beginnen." },
            ],
            gross: euros(1550n),
            tax: euros(248n),
          },
          way: way ? { kind: "card", brand: "visa", last4: "4242" } : undefined,
        });
      },
      orderAgain: (req) => {
        ordered.push(req);
        const why = refuse.shift();
        if (why) throw why;
        return { token: "t".repeat(32), number: "B7K2-9QXM", invoiceId: "i1", paying: way };
      },
    });
  });
  return { asked, ordered, transport };
}

const show = (s: ReturnType<typeof server>) =>
  renderWithApi(<OrderMore customerId="c1" pause={0} />, s.transport);

describe("OrderMore", () => {
  it("orders with one click, in the language of their bills", async () => {
    const s = server();
    const { container } = show(s);
    expect(await screen.findByRole("heading", { name: "Mehr bestellen" })).toBeVisible();
    const button = await screen.findByRole("button", { name: "Zahlungspflichtig bestellen" });
    expect(screen.getByText(/über: Visa-Karte mit den Endziffern 4242/)).toBeVisible();
    // Neither who they are nor how they pay is asked for again.
    expect(screen.queryByLabelText("E-Mail-Adresse")).toBeNull();
    await expectAccessible(container);
    // The words are right above the button.
    expect(button.previousElementSibling).toBe(
      screen.getByRole("list", { name: "Ihre Bestellung" }),
    );

    fireEvent.click(screen.getByRole("radio", { name: /im Jahr/ }));
    await screen.findByText("Preis: year");
    fireEvent.click(button);
    expect(await screen.findByText("Dieses Häkchen ist für die Bestellung nötig")).toBeVisible();
    expect(s.ordered).toHaveLength(0);
    fireEvent.click(screen.getByRole("checkbox", { name: /^Ich verlange/ }));
    fireEvent.change(screen.getByLabelText(/^Ihre Domain/), { target: { value: "anna.example" } });
    fireEvent.click(button);
    expect(await screen.findByText("Vielen Dank für Ihre Bestellung")).toBeVisible();
    expect(s.ordered).toHaveLength(1);
    expect(s.ordered[0]).toMatchObject({
      customerId: "c1",
      priceId: "year",
      facts: ["Preis: year", "Es verlängert sich von selbst."],
      begins: SiteBegins.WORD_PRESS,
      domain: "anna.example",
    });
    expect(screen.getByText(/wird mit dem bezahlt, was Sie dafür hinterlegt haben/)).toBeVisible();
    expect(screen.getByRole("link", { name: "Sehen, wie es weitergeht" })).toHaveAttribute(
      "href",
      `/store/done/${"t".repeat(32)}?language=de`,
    );
    expect(screen.queryByRole("link", { name: "Rechnung ansehen und bezahlen" })).toBeNull();
    await expectAccessible(container);
  });

  it("begins with what they chose already", async () => {
    const s = server();
    renderWithApi(<OrderMore customerId="c1" product="p2" pause={0} />, s.transport);
    expect(await screen.findByRole("radio", { name: /^Eine Stunde Hilfe/ })).toBeChecked();
    await screen.findByText("Preis: hour");
  });

  it("has no wishes for what makes no site, and leads to the bill", async () => {
    const s = server({ way: false });
    show(s);
    fireEvent.click(await screen.findByRole("radio", { name: /Eine Stunde Hilfe/ }));
    await screen.findByText("Preis: hour");
    expect(screen.queryByLabelText(/^Ihre Domain/)).toBeNull();
    expect(screen.getByText(/Sie bekommen dafür eine Rechnung/)).toBeVisible();
    fireEvent.click(screen.getByRole("checkbox", { name: /^Ich verlange/ }));
    fireEvent.click(screen.getByRole("button", { name: "Zahlungspflichtig bestellen" }));
    expect(
      await screen.findByRole("link", { name: "Rechnung ansehen und bezahlen" }),
    ).toHaveAttribute("href", "/panel/bills/c1/i1");
    expect(s.ordered[0]).toMatchObject({ priceId: "hour", begins: SiteBegins.UNSPECIFIED });
    fireEvent.click(screen.getByRole("button", { name: "Noch etwas bestellen" }));
    expect(await screen.findByRole("radio", { name: /Kleines Hosting/ })).toBeVisible();
  });

  it("keeps the key of an order whose answer was lost, and not that of one that was refused", async () => {
    const s = server({
      refuse: [
        new ConnectError("HTTP 502", Code.Unavailable),
        new ConnectError("es hat sich etwas geändert", Code.Aborted),
      ],
    });
    show(s);
    const button = await screen.findByRole("button", { name: "Zahlungspflichtig bestellen" });
    fireEvent.click(screen.getByRole("checkbox", { name: /^Ich verlange/ }));
    for (const n of [1, 2, 3]) {
      await waitFor(() => expect(button).toBeEnabled());
      await waitFor(() => expect(s.asked).toHaveLength(n));
      await waitFor(() =>
        expect(screen.getByRole("complementary")).toHaveAttribute("aria-busy", "false"),
      );
      fireEvent.click(button);
      await waitFor(() => expect(s.ordered).toHaveLength(n));
      if (n < 3) await screen.findByRole("alert");
    }
    expect(await screen.findByText("Vielen Dank für Ihre Bestellung")).toBeVisible();
    const [lost, refused, taken] = s.ordered.map((o) => o.key);
    expect(refused).toBe(lost);
    expect(taken).not.toBe(refused);
  });

  it("says why they cannot order now", async () => {
    show(server({ goods: { shop, problem: "Ihre erste Bestellung wartet noch" } }));
    expect(await screen.findByText("Ihre erste Bestellung wartet noch.")).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
  });

  it("says so where nothing is on sale", async () => {
    show(server({ goods: { shop: { language: "en", host: "Ada Hosting" } } }));
    expect(await screen.findByText("There is nothing on sale now.")).toBeVisible();
    expect(within(document.body).queryByRole("button")).toBeNull();
  });
});
