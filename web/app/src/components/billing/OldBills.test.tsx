// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOldBillsResponseSchema,
  OldBillState,
  OldBillsService,
  ReadOldBillResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AskedBill, OldBills } from "./OldBills.tsx";

const on = (day: string) => timestampFromDate(new Date(`${day}T00:00:00Z`));

const paid = {
  id: 90n,
  number: "2025-90",
  issuedOn: on("2025-05-01"),
  dueOn: on("2025-05-15"),
  paidOn: on("2025-05-03"),
  state: OldBillState.PAID,
  currency: "EUR",
  total: "1190.00",
};

function show(bills: object[], own = false, ui?: ReactNode) {
  const calls: string[] = [];
  const view = renderWithApi(
    ui ?? <OldBills customerId="c1" own={own} />,
    createRouterTransport(({ service }) => {
      service(OldBillsService, {
        listOldBills: (r) => {
          calls.push(`list ${r.customerId} ${r.skip}`);
          return create(ListOldBillsResponseSchema, {
            bills,
            next: r.skip === 0 && bills.length > 1 ? 2 : 0,
          });
        },
        readOldBill: (r) => {
          calls.push(`read ${r.customerId} ${r.id}`);
          if (r.id === 5n) throw new ConnectError("away", Code.Unavailable);
          if (r.id !== 90n || r.customerId === "c0")
            throw new ConnectError("there is no such bill", Code.NotFound);
          return create(ReadOldBillResponseSchema, {
            bill: paid,
            lines: [
              { text: "Small\nshoes.example", amount: "1000.00" },
              { text: "A gift", amount: "-0.00" },
            ],
            net: "1000.00",
            tax: "190.00",
            firm: "Ada Hosting",
            invoiceId: "i1",
          });
        },
      });
    }),
  );
  return { calls, ...view };
}

describe("the bills from before", () => {
  it("lists them, and shows what stood on one", async () => {
    const { calls, container } = show(
      [paid, { ...paid, id: 91n, number: "91", state: OldBillState.OPEN, paidOn: undefined }],
      true,
    );
    const list = await screen.findByRole("list", { name: "Bills from before" });
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent("Bill 2025-90Paid");
    expect(first).toHaveTextContent("€1,190.00");
    // The day is the same one in every time zone.
    expect(first).toHaveTextContent(/\b1\b.*2025 · paid on .*\b3\b/);
    expect(second).toHaveTextContent("Was open");
    expect(second).not.toHaveTextContent("paid on");
    expect(screen.getByText(/written before your account came here/)).toBeVisible();
    await expectAccessible(container);

    fireEvent.click(within(list).getByRole("button", { name: "Bill 2025-90" }));
    const d = within(await screen.findByRole("dialog"));
    expect(
      within(await d.findByRole("list", { name: "What it was for" })).getAllByRole("listitem"),
    ).toHaveLength(2);
    expect(d.getByText("Tax").nextSibling).toHaveTextContent("€190.00");
    expect(d.getByText("Sum").nextSibling).toHaveTextContent("€1,190.00");
    expect(d.queryByText("Paid with credit")).toBeNull();
    expect(d.getByText(/Written by Ada Hosting\. This is what the bill said/)).toBeVisible();
    expect(d.getByRole("link", { name: "Go to what is to be paid" })).toHaveAttribute(
      "href",
      "/panel/bills/c1/i1",
    );
    fireEvent.click(d.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "Older ones" }));
    await waitFor(() => expect(calls).toContain("list c1 2"));
    fireEvent.click(await screen.findByRole("button", { name: "Newer ones" }));
    fireEvent.click(await screen.findByRole("button", { name: "Bill 91" }));
    expect(await screen.findByText(/There is no such bill/)).toBeVisible();
  });

  it("is not there for whoever has none", async () => {
    const { calls, container } = show([]);
    await waitFor(() => expect(calls).toEqual(["list c1 0"]));
    await waitFor(() => expect(container).toHaveTextContent(""));
    expect(screen.queryByRole("heading")).toBeNull();
  });

  it("opens the one that an old address names, whichever customer has it", async () => {
    let closed = 0;
    const asked = (id: bigint) => (
      <AskedBill customerIds={["c0", "c1"]} id={id} onClose={() => closed++} />
    );
    const found = show([], true, asked(90n));
    const d = within(await screen.findByRole("dialog"));
    expect(d.getByRole("heading", { name: "Bill 2025-90" })).toBeVisible();
    expect(found.calls.slice(0, 2)).toEqual(["read c0 90", "read c1 90"]);
    fireEvent.click(d.getByRole("button", { name: "Close" }));
    expect(closed).toBe(1);
    found.unmount();
    for (const [id, text] of [
      [7n, "The bill that you have looked for is not here"],
      [5n, /away/i],
    ] as const) {
      const { unmount } = show([], true, asked(id));
      expect(await screen.findByText(text)).toBeVisible();
      expect(screen.queryByRole("dialog")).toBeNull();
      unmount();
    }
  });
});
