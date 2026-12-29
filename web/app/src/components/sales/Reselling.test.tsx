// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ChangeService,
  type ChangeSubscriptionRequest,
  type CreateProductRequest,
  CreateProductResponseSchema,
  EndingRule,
  GetInstallationResponseSchema,
  ListCurrenciesResponseSchema,
  ListResellerPlansResponseSchema,
  Period,
  PriceSchema,
  ProductKind,
  ProductService,
  ReadEndingResponseSchema,
  ResellerService,
  SellerService,
  SetupService,
  SubscriptionSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Feature } from "../../lib/setup.ts";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ChangeForm } from "./ChangeIt.tsx";
import { EndingSentences } from "./EndIt.tsx";
import { ProductForm } from "./ProductForm.tsx";
import { SubscriptionItem } from "./SubscriptionItem.tsx";

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const price = (id: string, units: bigint) =>
  create(PriceSchema, { id, period: Period.MONTH, amount: euro(units), taxIncluded: true });

/** What makes somebody a reseller (ADR-0068, decision 16). */
const reselling = create(SubscriptionSchema, {
  id: "s1",
  productName: "Reseller 50",
  kind: ProductKind.RESELLING,
  resellerPlanName: "Fifty",
  price: price("m1", 4760n),
});

function server(features: string[], plans = 1) {
  const calls = {
    made: [] as CreateProductRequest[],
    changed: [] as ChangeSubscriptionRequest[],
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features }),
    });
    service(SellerService, {
      listCurrencies: () => create(ListCurrenciesResponseSchema, {}),
    });
    service(ProductService, {
      createProduct: (r) => {
        calls.made.push(r);
        return create(CreateProductResponseSchema, {});
      },
    });
    service(ResellerService, {
      listResellerPlans: () =>
        create(ListResellerPlansResponseSchema, {
          plans: [{ id: "rp1", name: "Ten", customers: 10, largestPlanName: "Medium" }].slice(
            0,
            plans,
          ),
        }),
    });
    service(ChangeService, {
      listChoices: () => ({
        choices: [
          {
            price: price("m2", 2380n),
            productName: "Reseller 10",
            pays: euro(2380n),
            tooMuch: ["12 customers, and the plan has 10"],
          },
        ],
      }),
      changeSubscription: (r) => {
        calls.changed.push(r);
        return {};
      },
    });
  });
  return { calls, transport };
}

describe("a product for resellers", () => {
  const form = <ProductForm language="en" onDone={async () => {}} />;

  it("comes with a plan for resellers", async () => {
    const { calls, transport } = server([Feature.Commerce, Feature.Resellers]);
    const { container } = renderWithApi(form, transport);
    fireEvent.click(await screen.findByRole("radio", { name: "Being a reseller" }));
    await screen.findByRole("option", { name: "Ten" });
    expect(screen.queryByLabelText("Plan")).toBeNull();
    fireEvent.change(screen.getByLabelText("Plan for resellers"), { target: { value: "rp1" } });
    expect(
      screen.getByText(/^10 customers · any number of projects · .* · no project above Medium$/),
    ).toBeVisible();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Reseller 10" } });
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Add product" }));
    await waitFor(() => expect(calls.made).toHaveLength(1));
    expect(calls.made[0]).toMatchObject({
      kind: ProductKind.RESELLING,
      details: { name: "Reseller 10", resellerPlanId: "rp1", planId: "", byHand: false },
    });
  });

  it("needs such a plan first", async () => {
    renderWithApi(form, server([Feature.Commerce, Feature.Resellers], 0).transport);
    fireEvent.click(await screen.findByRole("radio", { name: "Being a reseller" }));
    expect(await screen.findByText(/^There are no plans for resellers yet/)).toBeVisible();
  });

  it("is no choice where nobody can be a reseller", async () => {
    renderWithApi(form, server([Feature.Commerce]).transport);
    expect(await screen.findByRole("radio", { name: "Hosting" })).toBeVisible();
    expect(screen.queryByRole("radio", { name: "Being a reseller" })).toBeNull();
  });
});

describe("somebody who is a reseller by a product", () => {
  it("reads what it is", async () => {
    renderWithApi(
      <ul>
        <SubscriptionItem subscription={reselling} />
      </ul>,
      server([]).transport,
    );
    expect(
      await screen.findByText("Being a reseller, with customers of one's own: the plan Fifty"),
    ).toBeVisible();
    expect(screen.queryByText(/^Project/)).toBeNull();
  });

  it("reads what the end means for their customers", async () => {
    const ending = create(ReadEndingResponseSchema, {
      endsOn: timestampFromDate(new Date("2027-03-03")),
      rule: EndingRule.PERIOD,
      reseller: true,
      resellerCustomers: 3,
    });
    const view = renderWithApi(
      <EndingSentences ending={ending} whose="yours" />,
      server([]).transport,
    );
    expect(
      await screen.findByText(
        "After that, you are no reseller any more. What your 3 customers have goes on for now, and you can change nothing there. Tell your host who is to look after them.",
      ),
    ).toBeVisible();
    view.unmount();
    renderWithApi(
      <EndingSentences ending={{ ...ending, resellerCustomers: 1 }} whose="theirs" />,
      server([]).transport,
    );
    expect(await screen.findByText(/They have 1 customer\. What these have goes on/)).toBeVisible();
  });

  it("makes room before they take a smaller plan", async () => {
    const { calls, transport } = server([]);
    const vain = vi.fn(async () => {});
    renderWithApi(
      <ChangeForm customerId="c1" subscription={reselling} onDone={vain} onCancel={() => {}} />,
      transport,
    );
    fireEvent.click(await screen.findByRole("radio", { name: /^Reseller 10/ }));
    const note = (await screen.findByText("It does not fit")).parentElement as HTMLElement;
    expect(
      within(note).getByText(
        "You have as a reseller: 12 customers, and the plan has 10. Make room first.",
      ),
    ).toBeVisible();
    expect(calls.changed).toHaveLength(0);
  });
});
