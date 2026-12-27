// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  FraudDecision,
  FraudService,
  type FraudWarningSchema,
  ListFraudWarningsResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { FraudWarnings } from "./FraudWarnings.tsx";

type Warning = MessageInitShape<typeof FraudWarningSchema>;

const at = timestampFromDate(new Date("2027-01-10T10:00:00Z"));
const eur = (units: bigint) => ({ currency: "EUR", units });
const stolen: Warning = {
  customerId: "c1",
  customerName: "Mallory",
  paymentId: "pi_1",
  invoiceId: "i1",
  invoiceNumber: "INV-0001",
  amount: eur(1550n),
  reason: "made_with_stolen_card",
  stopped: true,
  heardAt: at,
};
const known: Warning = {
  ...stolen,
  customerId: "c2",
  customerName: "Anna",
  paymentId: "pi_2",
  stopped: false,
  taken: true,
};

function show(warnings: Warning[], canManage = true, customerId?: string) {
  const calls: unknown[] = [];
  let left = warnings;
  const view = renderWithApi(
    <FraudWarnings canManage={canManage} customerId={customerId} />,
    createRouterTransport(({ service }) => {
      service(FraudService, {
        listFraudWarnings: (req) => {
          calls.push({ list: req.customerId });
          return create(ListFraudWarningsResponseSchema, { warnings: left });
        },
        letWarnedGoOn: (req) => {
          calls.push({ goOn: req.customerId });
          left = left.filter((w) => w.customerId !== req.customerId);
          return {};
        },
        endWarned: (req) => {
          calls.push({ end: req.customerId });
          if (req.customerId === "c3")
            throw new ConnectError("bills wait", Code.FailedPrecondition);
          left = left.filter((w) => w.customerId !== req.customerId);
          return { givesBack: eur(3100n) };
        },
      });
    }),
  );
  return { ...view, calls };
}

describe("FraudWarnings", () => {
  it("says who is suspended, and ends all of it after a second look", async () => {
    const { calls, container } = show([stolen, { ...stolen, paymentId: "pi_3" }, known]);
    const list = await screen.findByRole("list", { name: "Warnings that wait for you" });
    const mallory = within(list)
      .getByRole("link", { name: "Mallory" })
      .closest("li") as HTMLElement;
    expect(mallory).toHaveTextContent("Suspended");
    expect(within(mallory).getAllByText(/Made with stolen card\./)).toHaveLength(2);
    await expectAccessible(container);
    fireEvent.click(
      within(mallory).getByRole("button", { name: "Give the money back, and end it…" }),
    );
    expect(calls).toEqual([{ list: "" }]);
    fireEvent.click(
      within(mallory).getByRole("button", { name: "Give it back, and end all of it" }),
    );
    expect(
      await screen.findByText("All that Mallory had has ended. €31.00 are on their way back."),
    ).toBeVisible();
    expect(calls).toContainEqual({ end: "c1" });
    expect(screen.queryByRole("link", { name: "Mallory" })).toBeNull();
  });

  it("lets people go on, and only asks about those whom the host knows", async () => {
    const { calls } = show([stolen, known]);
    fireEvent.click(await screen.findByRole("button", { name: "Let them go on" }));
    expect(
      await screen.findByText("Mallory goes on as before, and has an email about it."),
    ).toBeVisible();
    const anna = (await screen.findByRole("link", { name: "Anna" })).closest("li") as HTMLElement;
    expect(anna).toHaveTextContent("nothing was suspended");
    expect(anna).toHaveTextContent("The bank has taken the money back already.");
    expect(within(anna).queryByRole("button", { name: /Give the money back/ })).toBeNull();
    fireEvent.click(within(anna).getByRole("button", { name: "All is well" }));
    expect(await screen.findByText("Noted.")).toBeVisible();
    expect(calls.filter((c) => "goOn" in (c as object))).toEqual([{ goOn: "c1" }, { goOn: "c2" }]);
  });

  it("says why it did not work", async () => {
    show([{ ...stolen, customerId: "c3" }]);
    fireEvent.click(
      await screen.findByRole("button", { name: "Give the money back, and end it…" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Give it back, and end all of it" }));
    expect(await screen.findByText(/Bills wait/)).toBeVisible();
    expect(screen.getByRole("link", { name: "Mallory" })).toBeVisible();
  });

  it("has what was decided, but not on the page of a customer", async () => {
    const past = { ...stolen, decision: FraudDecision.GAVE_BACK, decidedAt: at, decidedBy: "Ada" };
    show([past], false);
    fireEvent.click(await screen.findByText("Decided in the last 90 days (1)"));
    expect(
      screen.getByText(/The money went back, and all of theirs ended\. By Ada\./),
    ).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("is not there without any", async () => {
    const { calls } = show([{ ...stolen, decision: FraudDecision.LET_GO }], true, "c1");
    await expect.poll(() => calls.length).toBe(1);
    expect(screen.queryByText("Warnings of banks")).toBeNull();
  });
});
