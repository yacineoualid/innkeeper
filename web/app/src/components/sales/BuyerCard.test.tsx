// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AcceptTaxNumberRequest,
  type Buyer,
  BuyerSchema,
  BuyerService,
  NumberState,
  ReadBuyerResponseSchema,
  SaleKind,
  type SaveBuyerRequest,
  TaxCaution,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BuyerCard } from "./BuyerCard.tsx";

const then = timestampFromMs(Date.UTC(2027, 0, 5));
const firm = create(BuyerSchema, {
  firm: true,
  name: "Boulangerie Anna SARL",
  address: { lines: ["1 rue du Pain"], postcode: "75001", city: "Paris", country: "FR" },
  taxNumber: "FR12345678901",
  updatedAt: then,
});

interface Calls {
  save: SaveBuyerRequest[];
  accept: AcceptTaxNumberRequest[];
  check: number;
}

function server(calls: Calls, buyer?: Buyer, refuse = "") {
  let now = buyer;
  return createRouterTransport(({ service }) => {
    service(BuyerService, {
      readBuyer: () =>
        create(ReadBuyerResponseSchema, {
          buyer: now,
          tax:
            now?.numberState === NumberState.ACCEPTED
              ? { kind: SaleKind.REVERSE, country: "FR", name: "VAT" }
              : {
                  kind: SaleKind.HOME,
                  country: "DE",
                  name: "VAT",
                  rate: 1900,
                  caution: now ? TaxCaution.NOT_PROVEN : TaxCaution.UNKNOWN,
                },
        }),
      saveBuyer: (req) => {
        calls.save.push(req);
        if (refuse) throw new ConnectError(refuse, Code.InvalidArgument);
        now = create(BuyerSchema, { ...(req.buyer ?? firm), updatedAt: then });
        return {};
      },
      checkTaxNumber: () => {
        calls.check++;
        throw new ConnectError(
          "the tax office was asked a moment ago: try again in a minute",
          Code.FailedPrecondition,
        );
      },
      acceptTaxNumber: (req) => {
        calls.accept.push(req);
        now = create(BuyerSchema, {
          ...firm,
          numberState: NumberState.ACCEPTED,
          acceptedBy: "Ada",
          acceptedWhy: req.why,
          numberAt: then,
        });
        return {};
      },
    });
  });
}

const none = (): Calls => ({ save: [], accept: [], check: 0 });

describe("BuyerCard", () => {
  it("asks a customer who they are, a firm for its tax number, too", async () => {
    const calls = none();
    const { container } = renderWithApi(
      <BuyerCard customerId="c1" title="Billing details" canManage />,
      server(calls),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Enter billing details…" }));
    const form = within(screen.getByRole("form", { name: "Billing details" }));
    expect(form.queryByLabelText("Tax number")).toBeNull();
    fireEvent.click(form.getByRole("radio", { name: /A firm/ }));
    fireEvent.change(form.getByLabelText(/^Legal name of the firm/), {
      target: { value: "Boulangerie Anna SARL" },
    });
    fireEvent.change(form.getByLabelText(/^Street and number/), {
      target: { value: "1 rue du Pain\nCour 2" },
    });
    fireEvent.change(form.getByLabelText(/^City/), { target: { value: "Paris" } });
    fireEvent.change(form.getByLabelText("Country"), { target: { value: "FR" } });
    fireEvent.change(form.getByLabelText("Tax number"), { target: { value: "FR12345678901" } });
    fireEvent.change(form.getByLabelText("Copies of bills go to"), {
      target: { value: "books@anna.example,two@anna.example ; three@anna.example" },
    });
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save billing details" }));
    expect(await screen.findByText("Boulangerie Anna SARL")).toBeVisible();
    expect(calls.save[0]).toMatchObject({
      customerId: "c1",
      buyer: {
        firm: true,
        taxNumber: "FR12345678901",
        copies: ["books@anna.example", "two@anna.example", "three@anna.example"],
        address: { lines: ["1 rue du Pain", "Cour 2"], city: "Paris", country: "FR" },
      },
    });
    // What the staff should look into is theirs.
    expect(screen.queryByText(/^Hosting:/)).toBeNull();
  });

  it("sends no tax number of a person, and keeps what was written when it is refused", async () => {
    const calls = none();
    renderWithApi(
      <BuyerCard customerId="c1" title="Billing details" canManage />,
      server(calls, firm, "choose a country"),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Change…" }));
    const form = within(screen.getByRole("form", { name: "Billing details" }));
    fireEvent.click(form.getByRole("radio", { name: /A person/ }));
    fireEvent.click(form.getByRole("button", { name: "Save billing details" }));
    expect(await form.findByText("Choose a country.")).toBeVisible();
    expect(form.getByLabelText(/^Name/)).toHaveValue("Boulangerie Anna SARL");
    expect(calls.save[0]?.buyer?.taxNumber).toBe("");
  });

  it("lets the staff accept a number that is not good, with a reason", async () => {
    const calls = none();
    const bad = create(BuyerSchema, { ...firm, numberState: NumberState.BAD, numberAt: then });
    renderWithApi(
      <BuyerCard customerId="c1" title="Billing details" canManage staff={{ canAccept: true }} />,
      server(calls, bad),
    );
    expect(await screen.findByText("Not valid")).toBeVisible();
    expect(screen.getByText("Hosting: 19% VAT of Germany, where you are.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Check it again" }));
    expect(await screen.findByText(/The tax office was asked a moment ago/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Accept it by hand…" }));
    const form = within(screen.getByRole("form", { name: "Accept the tax number" }));
    fireEvent.change(form.getByLabelText("Why it is good"), { target: { value: "A letter" } });
    fireEvent.click(form.getByRole("button", { name: "Accept it" }));
    expect(await screen.findByText(/Accepted by hand on .* by Ada: A letter/)).toBeVisible();
    expect(screen.getByText(/the firm pays it in France itself/)).toBeVisible();
    expect(calls.accept[0]).toMatchObject({ customerId: "c1", why: "A letter" });
    expect(screen.queryByRole("button", { name: /Accept it by hand/ })).toBeNull();
  });

  it("offers a customer no accepting, and nothing to somebody who only reads", async () => {
    const asking = create(BuyerSchema, { ...firm, numberState: NumberState.ASKING });
    const first = renderWithApi(
      <BuyerCard customerId="c1" title="Billing details" canManage />,
      server(none(), asking),
    );
    expect(await screen.findByText(/has not answered yet/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Accept/ })).toBeNull();
    first.unmount();
    renderWithApi(
      <BuyerCard customerId="c1" title="Billing details" canManage={false} />,
      server(none(), asking),
    );
    expect(await screen.findByText("Being checked")).toBeVisible();
    await waitFor(() => expect(screen.queryByRole("button")).toBeNull());
  });
});
