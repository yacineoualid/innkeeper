// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  type AgreePriceRequest,
  AgreePriceResponseSchema,
  ChangeService,
  type ChangeSubscriptionRequest,
  type CreateProjectRequest,
  CreateProjectResponseSchema,
  CustomerSchema,
  DiscountSchema,
  EndingRule,
  EndingService,
  type EndSubscriptionRequest,
  GetInstallationResponseSchema,
  HostingService,
  LimitKind,
  ListAccountsResponseSchema,
  ListPlacesResponseSchema,
  ListProductsResponseSchema,
  ListSubscriptionsResponseSchema,
  OfferState,
  Period,
  PlaceService,
  type PlanEndingRequest,
  PriceChangeService,
  PriceOfferSchema,
  PriceSchema,
  ProductKind,
  ProductSchema,
  ProductService,
  ReadRenewalsResponseSchema,
  RenewalService,
  type SayWhyItEndsRequest,
  type SetBilledToRequest,
  SetupService,
  Shelf,
  type StartSubscriptionRequest,
  StartSubscriptionResponseSchema,
  type Subscription,
  SubscriptionSchema,
  SubscriptionService,
  VoucherKind,
  WithdrawalService,
  type WithdrawFromRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { NewInPlaces } from "../panel/OwnProjects.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { CustomerProducts } from "./CustomerProducts.tsx";
import { CustomerHas } from "./own/CustomerHas.tsx";

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const monthly = create(PriceSchema, {
  id: "m1",
  period: Period.MONTH,
  amount: euro(500n),
  taxIncluded: true,
});
const hosting = create(SubscriptionSchema, {
  id: "s1",
  productName: "Small hosting",
  kind: ProductKind.HOSTING,
  planName: "Small",
  price: monthly,
  agreed: euro(400n),
  agreedBy: "Ada",
  projectId: "a1",
  projectName: "bakery",
  startedAt: { seconds: 1_800_000_000n },
});
const room = create(SubscriptionSchema, {
  id: "s2",
  productName: "More room",
  kind: ProductKind.EXTRA,
  extras: [{ kind: LimitKind.DISK_SPACE, most: 5n << 30n }],
  price: monthly,
  projectId: "a1",
  projectName: "bakery",
  startedAt: { seconds: 1_800_000_000n },
});
const over = create(SubscriptionSchema, {
  ...room,
  id: "s3",
  productName: "An hour of work",
  kind: ProductKind.OTHER,
  extras: [],
  projectId: "",
  projectName: "",
  endedAt: timestampFromMs(1_800_086_400_000),
});

type On = {
  withdraw?: (r: WithdrawFromRequest) => void;
  refuse?: (id: string) => void;
  start?: (r: StartSubscriptionRequest) => void;
  agree?: (r: AgreePriceRequest) => void;
  end?: (r: EndSubscriptionRequest) => void;
  plan?: (r: PlanEndingRequest) => void;
  keep?: (id: string) => void;
  why?: (r: SayWhyItEndsRequest) => void;
  change?: (r: ChangeSubscriptionRequest) => void;
  answer?: (agree: boolean) => void;
  project?: (r: CreateProjectRequest) => void;
  until?: (r: SetBilledToRequest) => void;
};

function server({
  subscriptions = [hosting, room, over],
  permissions = ["sales.manage", "customers.read", "billing.manage"],
  features = ["commerce", "customers"],
  customer = false,
  withdraws = false,
  sellsMore = false,
  on = {},
}: {
  subscriptions?: Subscription[];
  permissions?: string[];
  features?: string[];
  customer?: boolean;
  withdraws?: boolean;
  sellsMore?: boolean;
  on?: On;
} = {}) {
  return createRouterTransport(({ service }) => {
    signedIn(
      service,
      customer
        ? { customers: [{ customerId: "c1", name: "Annas Bakery", permissions }] }
        : { role: "billing", permissions },
    );
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features }),
    });
    service(HostingService, {
      listAccounts: () =>
        create(ListAccountsResponseSchema, {
          accounts: [
            { id: "a1", name: "bakery", customerId: "c1" },
            { id: "a2", name: "other", customerId: "c2" },
          ],
        }),
    });
    service(ProductService, {
      listProducts: () =>
        create(ListProductsResponseSchema, {
          products: [
            create(ProductSchema, {
              id: "p1",
              kind: ProductKind.HOSTING,
              name: "Small hosting",
              planName: "Small",
              shelf: Shelf.ON_SALE,
              prices: [monthly, { ...monthly, id: "y1", period: Period.YEAR }],
            }),
            create(ProductSchema, {
              id: "p2",
              kind: ProductKind.EXTRA,
              name: "More room",
              shelf: Shelf.ON_REQUEST,
              prices: [monthly],
            }),
            create(ProductSchema, {
              id: "p3",
              name: "Retired hosting",
              shelf: Shelf.RETIRED,
              prices: [monthly],
            }),
          ],
        }),
    });
    service(SubscriptionService, {
      listSubscriptions: () => create(ListSubscriptionsResponseSchema, { subscriptions }),
      startSubscription: (r) => {
        on.start?.(r);
        return create(StartSubscriptionResponseSchema);
      },
      agreePrice: (r) => {
        on.agree?.(r);
        return create(AgreePriceResponseSchema);
      },
    });
    service(PriceChangeService, {
      answerPriceChange: (r) => {
        on.answer?.(r.agree);
        return {};
      },
    });
    service(ChangeService, {
      listChoices: () => ({
        choices: [
          {
            price: { ...monthly, id: "tiny" },
            productName: "Tiny hosting",
            pays: euro(300n),
            from: timestampFromMs(Date.UTC(2027, 1, 4)),
            tooMuch: ["2 sites, and the plan has 1"],
          },
          {
            price: { ...monthly, id: "large" },
            productName: "Large hosting",
            productDescription: "For shops",
            pays: euro(3000n),
            from: timestampFromMs(Date.UTC(2027, 0, 24)),
            atOnce: true,
            bill: euro(1065n),
            comesBack: euro(355n),
          },
        ],
      }),
      changeSubscription: (r) => {
        on.change?.(r);
        return {};
      },
    });
    service(AgainService, {
      listGoods: () => ({
        shop: { open: sellsMore, goods: sellsMore ? [{ productId: "p1", name: "Small" }] : [] },
      }),
    });
    service(WithdrawalService, {
      listRights: () => ({
        rights: withdraws
          ? [
              {
                subscriptionId: "s1",
                until: timestampFromMs(Date.UTC(2027, 0, 18)),
                back: euro(1425n),
                kept: euro(125n),
                projectName: "bakery",
              },
            ]
          : [],
        waiting: withdraws
          ? [
              {
                id: "w1",
                receivedAt: timestampFromMs(Date.UTC(2027, 0, 10, 10)),
                stopsAt: timestampFromMs(Date.UTC(2027, 0, 11, 10)),
                what: "More room (bakery)",
                name: "Anna Müller",
              },
            ]
          : [],
      }),
      withdrawFrom: (r) => {
        on.withdraw?.(r);
        return {};
      },
      refuseWithdrawal: (r) => {
        on.refuse?.(r.id);
        return {};
      },
    });
    service(EndingService, {
      readEnding: () => ({
        endsOn: timestampFromMs(Date.UTC(2027, 1, 3)),
        rule: EndingRule.PERIOD,
        projectName: "bakery",
        extras: ["More room"],
        comesBack: euro(1200n),
      }),
      planEnding: (r) => {
        on.plan?.(r);
        return {};
      },
      sayWhyItEnds: (r) => {
        on.why?.(r);
        return {};
      },
      takeBackEnding: (r) => {
        on.keep?.(r.subscriptionId);
        return {};
      },
      endSubscription: (r) => {
        on.end?.(r);
        return {};
      },
    });
    service(RenewalService, {
      readRenewals: () =>
        create(ReadRenewalsResponseSchema, {
          automatic: true,
          coming: [{ billOn: timestampFromMs(Date.UTC(2027, 0, 21)), gross: euro(1000n) }],
        }),
      setBilledTo: (r) => {
        on.until?.(r);
        return {};
      },
    });
    service(PlaceService, {
      listPlaces: () =>
        create(ListPlacesResponseSchema, {
          places: [
            { planId: "plan1", planName: "Small", places: 1, taken: 1 },
            {
              planId: "plan1",
              planName: "Small",
              places: 1,
              taken: 0,
              subscriptionId: "s1",
              productName: "Small hosting",
            },
          ],
        }),
      createProject: (r) => {
        on.project?.(r);
        return create(CreateProjectResponseSchema);
      },
    });
  });
}

const bakery = create(CustomerSchema, { id: "c1", name: "Annas Bakery" });
const show = (options?: Parameters<typeof server>[0]) =>
  renderWithApi(<CustomerProducts customer={bakery} />, server(options));

describe("what a customer has, for the staff", () => {
  it("shows products with their projects and prices", async () => {
    const { container } = show();
    const list = await screen.findByRole("list", { name: "What they have" });
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent("The place for a project with the plan Small");
    expect(first).toHaveTextContent(
      "€4.00 a month, with tax · agreed by Ada, instead of €5.00 a month, with tax",
    );
    expect(first).toHaveTextContent("Project: bakery");
    expect(second).toHaveTextContent("5 GiB more disk space");
    expect(second).toHaveTextContent("For the project bakery");
    expect(screen.getByText("What they had (1)")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("gives them an extra for a project, at an agreed price", async () => {
    const start = vi.fn();
    show({ subscriptions: [], on: { start } });
    const form = await screen.findByRole("form", { name: "Give them a product" });
    await within(form).findByRole("option", { name: "More room" });
    // What nobody can get is not offered.
    expect(within(form).queryByRole("option", { name: "Retired hosting" })).toBeNull();
    fireEvent.change(within(form).getByLabelText("Product"), { target: { value: "p2" } });
    const project = within(form).getByLabelText("For the project");
    // Only their own projects.
    expect(within(project).queryByRole("option", { name: "other" })).toBeNull();
    fireEvent.change(project, { target: { value: "a1" } });
    fireEvent.click(within(form).getByLabelText("We agreed on another amount"));
    const give = within(form).getByRole("button", { name: "Give it to Annas Bakery" });
    fireEvent.click(give);
    expect(await within(form).findByText("Enter an amount such as 5.90 EUR.")).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Amount in EUR"), { target: { value: "0,50" } });
    fireEvent.click(give);
    await waitFor(() => expect(start).toHaveBeenCalledTimes(1));
    expect(start.mock.calls[0]?.[0]).toMatchObject({
      customerId: "c1",
      productId: "p2",
      priceId: "m1",
      projectId: "a1",
      agreed: euro(50n),
    });
  });

  it("gives them hosting, with a place in which they make a project", async () => {
    const start = vi.fn();
    show({ subscriptions: [], on: { start } });
    const form = await screen.findByRole("form", { name: "Give them a product" });
    await within(form).findByRole("option", { name: "Small hosting" });
    fireEvent.change(within(form).getByLabelText("Product"), { target: { value: "p1" } });
    fireEvent.change(within(form).getByLabelText("Price"), { target: { value: "y1" } });
    fireEvent.change(within(form).getByLabelText("Voucher"), { target: { value: "welcome" } });
    fireEvent.click(within(form).getByRole("button", { name: "Give it to Annas Bakery" }));
    await waitFor(() => expect(start).toHaveBeenCalledTimes(1));
    const r = start.mock.calls[0]?.[0] as StartSubscriptionRequest;
    expect([r.priceId, r.projectId, r.agreed, r.voucher]).toEqual(["y1", "", undefined, "welcome"]);
  });

  it("says what a voucher takes off, and for how long", async () => {
    const discount = create(DiscountSchema, {
      code: "WELCOME",
      kind: VoucherKind.PERCENT,
      percent: 5000,
      periodsLeft: 2,
      pays: { gross: euro(250n) },
    });
    show({ subscriptions: [create(SubscriptionSchema, { ...room, discount })] });
    const list = await screen.findByRole("list", { name: "What they have" });
    expect(list).toHaveTextContent("50% off with WELCOME, so €2.50, for 2 more months");
  });

  it("says what comes next, and until when something is billed", async () => {
    const until = vi.fn();
    const start = vi.fn();
    const paid = { ...hosting, renews: true, billedTo: timestampFromMs(Date.UTC(2027, 1, 3)) };
    show({
      subscriptions: [paid],
      permissions: ["sales.manage", "sales.read", "customers.read"],
      on: { until, start },
    });
    expect(
      await screen.findByText(/Billed until February 3, 2027|Billed until Feb 3/),
    ).toBeVisible();
    expect(screen.getByText(/it renews by itself/)).toBeVisible();
    expect(await screen.findByText("€10.00")).toBeVisible();
    fireEvent.click(
      screen.getByRole("button", { name: "Billed until… for Small hosting (bakery)" }),
    );
    const day = screen.getByLabelText("Last day that is paid");
    expect(day).toHaveValue("2027-02-03");
    fireEvent.change(day, { target: { value: "2027-02-28" } });
    fireEvent.click(screen.getByRole("button", { name: "Save the day" }));
    await waitFor(() => expect(until).toHaveBeenCalledOnce());
    expect(until.mock.calls[0]?.[0]).toMatchObject({
      subscriptionId: "s1",
      billedTo: timestampFromMs(Date.UTC(2027, 1, 28)),
    });

    fireEvent.change(await screen.findByLabelText("Product"), { target: { value: "p1" } });
    fireEvent.click(screen.getByLabelText("Bill it now, and before each new period"));
    fireEvent.click(screen.getByRole("button", { name: "Give it to Annas Bakery" }));
    await waitFor(() => expect(start).toHaveBeenCalledOnce());
    expect(start.mock.calls[0]?.[0]).toMatchObject({ withoutBill: true });
  });

  it("agrees on a price, and goes back to the product's", async () => {
    const agree = vi.fn();
    show({ on: { agree } });
    const name = "Small hosting (bakery)";
    fireEvent.click(await screen.findByRole("button", { name: `Agree on a price for ${name}` }));
    const form = screen.getByRole("form", { name: `Price of ${name}` });
    const amount = within(form).getByLabelText("Amount in EUR");
    expect(amount).toHaveValue("4.00");
    fireEvent.change(amount, { target: { value: "" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save the price" }));
    await waitFor(() => expect(agree).toHaveBeenCalledTimes(1));
    expect(agree.mock.calls[0]?.[0].agreed).toBeUndefined();
  });

  it("ends something for them, now or on a day", async () => {
    const end = vi.fn();
    const plan = vi.fn();
    const { container } = show({ on: { end, plan } });
    fireEvent.click(await screen.findByRole("button", { name: "End… Small hosting (bakery)" }));
    expect(await screen.findByText(/They were billed €12.00 for the time after/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("radio", { name: /On a day/ }));
    fireEvent.click(screen.getByRole("button", { name: "End Small hosting" }));
    expect(await screen.findByText("Enter the last day.")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Last day"), { target: { value: "2027-03-31" } });
    fireEvent.click(screen.getByLabelText("Keep bakery running"));
    fireEvent.click(screen.getByRole("button", { name: "End Small hosting" }));
    await waitFor(() => expect(end).toHaveBeenCalledTimes(1));
    expect(end.mock.calls[0]?.[0]).toMatchObject({
      customerId: "c1",
      subscriptionId: "s1",
      endsOn: timestampFromMs(Date.UTC(2027, 2, 31)),
      keepProject: true,
      keepMoney: false,
    });

    fireEvent.click(await screen.findByRole("button", { name: "End… Small hosting (bakery)" }));
    fireEvent.click(screen.getByRole("radio", { name: /As if they ended it today/ }));
    fireEvent.click(screen.getByRole("button", { name: "End Small hosting" }));
    await waitFor(() => expect(plan).toHaveBeenCalledTimes(1));
  });

  it("shows support what there is, without prices and buttons", async () => {
    const without = [hosting, room].map((s) =>
      create(SubscriptionSchema, { ...s, price: undefined, agreed: undefined, agreedBy: "" }),
    );
    show({ subscriptions: without, permissions: ["customers.read"] });
    const list = await screen.findByRole("list", { name: "What they have" });
    expect(list).toHaveTextContent("Small hosting");
    expect(list).not.toHaveTextContent("€");
    expect(screen.queryByRole("form", { name: "Give them a product" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^End/ })).toBeNull();
  });

  it("is not there where nothing is sold", async () => {
    const listed = vi.fn();
    show({ features: ["customers"], on: { start: listed } });
    await waitFor(() => expect(screen.queryByText("What they have")).toBeNull());
  });
});

describe("what a customer has, for its owners", () => {
  it("lets them end something, and take that back", async () => {
    const plan = vi.fn();
    const keep = vi.fn();
    const ends = { ...room, id: "s4", endsOn: timestampFromMs(Date.UTC(2027, 1, 3)) };
    const { container } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, subscriptions: [hosting, ends, over], on: { plan, keep } }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "End it…: Small hosting (bakery)" }));
    const box = await screen.findByRole("region", { name: "End Small hosting (bakery)" });
    expect(await within(box).findByText(/You were billed €12.00 for the time after/)).toBeVisible();
    expect(box).toHaveTextContent("the project bakery is suspended");
    expect(box).toHaveTextContent("These end with it: More room.");
    await expectAccessible(container);
    fireEvent.click(within(box).getByRole("button", { name: /^End it on / }));
    await waitFor(() => expect(plan).toHaveBeenCalledOnce());
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(await screen.findByText(/for bakery · Ends on /)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "It ends…: More room (bakery)" }));
    fireEvent.click(
      await screen.findByRole("button", { name: "Let it go on: More room (bakery)" }),
    );
    await waitFor(() => expect(keep).toHaveBeenCalledWith("s4"));
    // What was paid once does not go on.
    expect(screen.queryByRole("button", { name: /End it…: An hour/, hidden: true })).toBeNull();
  });

  it("asks why once it is done, and nobody has to answer", async () => {
    const why = vi.fn();
    const subscriptions = [hosting];
    const plan = () => {
      subscriptions[0] = { ...hosting, endsOn: timestampFromMs(Date.UTC(2027, 1, 3)) };
    };
    const { container } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, subscriptions, on: { plan, why } }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "End it…: Small hosting (bakery)" }));
    expect(screen.queryByRole("form", { name: /^Why/ })).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: /^End it on / }));
    const form = within(
      await screen.findByRole("form", { name: "Why you end Small hosting (bakery)" }),
    );
    // It has ended already.
    expect(screen.getByRole("button", { name: /^Let it go on/ })).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Tell your host" }));
    expect(form.getByText("Write something first, or leave it.")).toBeVisible();
    expect(why).not.toHaveBeenCalled();
    fireEvent.change(form.getByRole("textbox"), { target: { value: "Too dear." } });
    fireEvent.click(form.getByRole("button", { name: "Tell your host" }));
    expect(await screen.findByText("Thank you. Your host can read it now.")).toBeVisible();
    expect(why).toHaveBeenCalledWith(
      expect.objectContaining({ customerId: "c1", subscriptionId: "s1", words: "Too dear." }),
    );
  });

  it("lets them withdraw within 14 days, and stop what was not them", async () => {
    const withdraw = vi.fn();
    const refuse = vi.fn();
    const { container } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({
        customer: true,
        subscriptions: [hosting, room],
        withdraws: true,
        on: { withdraw, refuse },
      }),
    );
    expect(await screen.findByText("Somebody withdrew from More room (bakery)")).toBeVisible();
    expect(screen.getByText(/in the name of Anna Müller/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "That was not us: let it go on" }));
    await waitFor(() => expect(refuse).toHaveBeenCalledWith("w1"));
    // Only what the law lets them has it.
    fireEvent.click(await screen.findByRole("button", { name: "More room" }));
    expect(await screen.findByRole("button", { name: /^End it/ })).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Withdraw/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    fireEvent.click(await screen.findByRole("button", { name: "End it…: Small hosting (bakery)" }));
    fireEvent.click(await screen.findByRole("button", { name: /^Withdraw from it/ }));
    const box = screen.getByRole("region", { name: "Withdraw from Small hosting (bakery)" });
    expect(box).toHaveTextContent("until January 18, 2027, without a reason");
    expect(box).toHaveTextContent("The project bakery is suspended at once");
    expect(box).toHaveTextContent("You get €14.25 back. €1.25 is for the days until today");
    await expectAccessible(container);
    fireEvent.click(within(box).getByRole("button", { name: "Confirm withdrawal" }));
    await waitFor(() => expect(withdraw).toHaveBeenCalledOnce());
    const sent = withdraw.mock.calls[0]?.[0] as WithdrawFromRequest;
    expect(sent).toMatchObject({ customerId: "c1", subscriptionId: "s1", withdrawalId: "" });
  });

  it("leads to what they can order, where something is on sale", async () => {
    const { unmount } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, sellsMore: true }),
    );
    const more = await screen.findByRole("list", { name: "Something more" });
    expect(within(more).getAllByRole("link")[0]).toHaveAttribute(
      "href",
      "/panel/order?customer=c1&product=p1",
    );
    unmount();
    renderWithApi(
      <CustomerHas customerId="c1" head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, sellsMore: true }),
    );
    await screen.findByRole("region", { name: "Small hosting (bakery)" });
    expect(screen.queryByRole("list", { name: "Something more" })).toBeNull();
  });

  it("lets the staff do it for them, and asks nobody who may not", async () => {
    show({ withdraws: true });
    fireEvent.click(
      await screen.findByRole("button", { name: "Withdraw… Small hosting (bakery)" }),
    );
    expect(screen.getByText(/They can withdraw from their order/)).toBeVisible();
    expect(screen.getByRole("button", { name: "It was not them: let it go on" })).toBeVisible();
  });

  it("asks them about a higher price, and tells the staff that it did", async () => {
    const answer = vi.fn();
    const offer = create(PriceOfferSchema, {
      state: OfferState.ASKED,
      amount: euro(1200n),
      from: timestampFromMs(Date.UTC(2027, 2, 4)),
    });
    const asked = create(SubscriptionSchema, { ...hosting, offer });
    const { container, unmount } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, subscriptions: [asked], on: { answer } }),
    );
    const box = await screen.findByRole("region", {
      name: "Another price for Small hosting (bakery)",
    });
    expect(box).toHaveTextContent("€12.00 a month for it from March 4, 2027 on");
    await expectAccessible(container);
    fireEvent.click(within(box).getByRole("button", { name: "I agree to €12.00" }));
    await waitFor(() => expect(answer).toHaveBeenCalledWith(true));
    unmount();
    show({ subscriptions: [asked] });
    expect(await screen.findByText(/^Asked for another price: €12.00/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /I agree/ })).toBeNull();
  });

  it("lets them change to something that fits", async () => {
    const change = vi.fn();
    const { container } = renderWithApi(
      <CustomerHas customerId="c1" canManage head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, subscriptions: [hosting], on: { change } }),
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Take another plan: Small hosting (bakery)" }),
    );
    fireEvent.click(await screen.findByRole("radio", { name: /Tiny hosting/ }));
    expect(screen.getByText(/2 sites, and the plan has 1/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Change to Tiny hosting" })).toBeDisabled();
    // What was agreed is for the old one only, and only the staff can hurry.
    expect(screen.getByText(/The agreed price of €4.00 is for Small hosting only/)).toBeVisible();
    expect(screen.queryByLabelText("At once")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: /Large hosting/ }));
    expect(
      screen.getByText(/The bill is €10.65, and a credit note takes back €3.55/),
    ).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Change to Large hosting" }));
    await waitFor(() => expect(change).toHaveBeenCalledOnce());
    expect(change.mock.calls[0]?.[0]).toMatchObject({
      customerId: "c1",
      subscriptionId: "s1",
      priceId: "large",
      atOnce: false,
    });
  });

  it("lets the staff change it at once, whatever the project has", async () => {
    const change = vi.fn();
    show({ on: { change } });
    fireEvent.click(await screen.findByRole("button", { name: "Change… Small hosting (bakery)" }));
    fireEvent.click(await screen.findByRole("radio", { name: /Tiny hosting/ }));
    fireEvent.click(screen.getByLabelText("At once"));
    expect(screen.getByText(/nothing can\s+be added/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Change to Tiny hosting" }));
    await waitFor(() => expect(change).toHaveBeenCalledOnce());
    expect(change.mock.calls[0]?.[0]).toMatchObject({ priceId: "tiny", atOnce: true });
  });

  it("shows products, prices and what they had", async () => {
    const { container } = renderWithApi(
      <CustomerHas customerId="c1" head={(says) => <h1>{says}</h1>} />,
      server({ customer: true, permissions: ["billing.read"] }),
    );
    const plan = await screen.findByRole("region", { name: "Small hosting (bakery)" });
    expect(plan).toHaveTextContent("€4.00 a month");
    expect(screen.getByRole("list", { name: "What you have besides" })).toHaveTextContent(
      "More room",
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(/^A plan and an extra\./);
    fireEvent.click(screen.getByRole("button", { name: /^What you had/ }));
    expect(screen.getByRole("list", { name: "What you had" })).toHaveTextContent("An hour of work");
    // They may read it, and change nothing.
    expect(screen.queryByRole("button", { name: /^(End it|Take another)/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "More: Small hosting (bakery)" }));
    const side = await screen.findByRole("dialog", { name: "Small hosting" });
    expect(side).toHaveTextContent("€4.00 a month");
    expect(within(side).getAllByRole("button")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("lets them make a project in the place of a product", async () => {
    const project = vi.fn();
    renderWithApi(
      <NewInPlaces />,
      server({ customer: true, permissions: ["projects.make"], on: { project } }),
    );
    const place = await screen.findByLabelText("Place");
    // The place of the plan besides is taken.
    expect(
      within(place)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Small hosting"]);
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "bakery2" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(project).toHaveBeenCalledTimes(1));
    expect(project.mock.calls[0]?.[0]).toMatchObject({
      customerId: "c1",
      subscriptionId: "s1",
      name: "bakery2",
    });
  });
});
