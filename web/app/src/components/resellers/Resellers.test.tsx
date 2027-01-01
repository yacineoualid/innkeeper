// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { type ConnectRouter, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  BackupService,
  type Brand,
  BrandSchema,
  BrandService,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  type CreateBrandRequest,
  CreateBrandResponseSchema,
  type CreateCustomerRequest,
  CreateCustomerResponseSchema,
  type CreatePlanRequest,
  CreatePlanResponseSchema,
  CustomerSchema,
  CustomerService,
  EndResellerResponseSchema,
  type GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  type GetOldServerResponse,
  GetOldServerResponseSchema,
  type GiveCustomersRequest,
  GiveCustomersResponseSchema,
  type GiveToResellerRequest,
  GiveToResellerResponseSchema,
  HostingService,
  LimitKind,
  ListAccountsResponseSchema,
  ListBrandsResponseSchema,
  ListCustomersResponseSchema,
  ListPlansResponseSchema,
  ListRemovedProjectsResponseSchema,
  ListResellerPlansResponseSchema,
  ListResellersResponseSchema,
  type MakeResellerRequest,
  MakeResellerResponseSchema,
  type MoveProjectRequest,
  MoveProjectResponseSchema,
  PeopleService,
  PlaceService,
  PlanSchema,
  PlanService,
  ReadResellerResponseSchema,
  type RemoveAccountRequest,
  RemoveAccountResponseSchema,
  ResellerPlanSchema,
  ResellerSchema,
  ResellerService,
  type ResellerStop,
  ResellerStopKind,
  ResellerStopSchema,
  type ResumeAccountRequest,
  ResumeAccountResponseSchema,
  type SaveResellerPlanRequest,
  SaveResellerPlanResponseSchema,
  type SetResellerPlanRequest,
  SetResellerPlanResponseSchema,
  SetupService,
  type SuspendAccountRequest,
  SuspendAccountResponseSchema,
  SuspensionKind,
  SuspensionSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { describePlan, starterPlans } from "../../lib/plans.ts";
import { describeResellerPlan, within as inside } from "../../lib/resellers.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { Feature } from "../../lib/setup.ts";
import { Brands } from "../brands/Brands.tsx";
import { Customers } from "../customers/Customers.tsx";
import { OneCustomer } from "../customers/one/OneCustomer.tsx";
import { PartOfCustomer } from "../customers/one/Part.tsx";
import { AccountList } from "../hosting/AccountList.tsx";
import { OldResellers } from "../moves/OldResellers.tsx";
import { PlanList } from "../plans/PlanList.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ResellerOverview } from "./ResellerOverview.tsx";
import { ResellerPlans } from "./ResellerPlans.tsx";
import { Resellers } from "./Resellers.tsx";
import { StopReseller, Stops } from "./StopReseller.tsx";

const GiB = 1024n ** 3n;

const all = [
  "hosting.read",
  "hosting.manage",
  "projects.read",
  "projects.manage",
  "projects.make",
  "customers.read",
  "customers.manage",
  "people.read",
  "people.manage",
  "plans.read",
  "plans.manage",
];

/** Rosa works for an agency, which is a customer of the host's. */
const rosa: MessageInitShape<typeof GetCurrentUserResponseSchema> = {
  user: { id: "rosa", name: "Rosa" },
  customers: [
    {
      customerId: "agency",
      name: "Rosas Agency",
      role: "owner",
      reseller: true,
      resellerPermissions: all,
    },
  ],
};

const agencyPlan = create(ResellerPlanSchema, {
  id: "rp1",
  name: "Agency",
  customers: 10,
  projects: 2,
  diskBytes: 100n * GiB,
  largestPlanId: "p1",
  largestPlanName: "Medium",
  resellers: 1,
});

const agency = create(ResellerSchema, {
  id: "agency",
  name: "Rosas Agency",
  customers: 1,
  projects: 2,
  promisedBytes: 20n * GiB,
  usedBytes: 3n * GiB,
  plan: agencyPlan,
});

const medium = starterPlans[1]?.limits ?? [];
const plans = starterPlans.map((p, i) => create(PlanSchema, { id: `p${i}`, ...p }));

const customers = [
  create(CustomerSchema, { id: "agency", name: "Rosas Agency", reseller: true, customers: 1 }),
  create(CustomerSchema, { id: "bakery", name: "Annas Bakery", resellerId: "agency", projects: 1 }),
  create(CustomerSchema, { id: "bikes", name: "Berts Bikes", owners: ["Bert"] }),
];

const shop = create(AccountSchema, {
  id: "a1",
  name: "shop",
  uid: 100000,
  home: "/home/shop",
  state: AccountState.READY,
  customerId: "bakery",
  customerName: "Annas Bakery",
  planId: "own1",
  planName: "Small",
  limits: { cpuPercent: 100, memoryBytes: GiB, processes: 100, diskBytes: 10n * GiB },
});

/** What the services are asked for. */
type Asked = {
  lists: string[];
  customers: CreateCustomerRequest[];
  accounts: CreateAccountRequest[];
  plans: CreatePlanRequest[];
  resellerPlans: SaveResellerPlanRequest[];
  given: GiveCustomersRequest[];
  projects: GiveToResellerRequest[];
  made: MakeResellerRequest[];
  set: SetResellerPlanRequest[];
  ended: string[];
  suspended: SuspendAccountRequest[];
  resumed: ResumeAccountRequest[];
  removed: RemoveAccountRequest[];
  moved: MoveProjectRequest[];
  brands: CreateBrandRequest[];
  stopped: string[];
};

function show(
  ui: ReactNode,
  {
    me = { role: "owner", permissions: all },
    accounts = [shop],
    own = [],
    resellerPlans = [agencyPlan],
    problem = "",
    ownBrand = false,
    brands = [],
    stops = [],
    sold = false,
  }: {
    me?: MessageInitShape<typeof GetCurrentUserResponseSchema>;
    accounts?: (typeof shop)[];
    own?: typeof plans;
    resellerPlans?: (typeof agencyPlan)[];
    problem?: string;
    ownBrand?: boolean;
    brands?: Brand[];
    stops?: ResellerStop[];
    sold?: boolean;
  } = {},
) {
  const asked: Asked = {
    lists: [],
    customers: [],
    accounts: [],
    plans: [],
    resellerPlans: [],
    given: [],
    projects: [],
    made: [],
    set: [],
    ended: [],
    suspended: [],
    resumed: [],
    removed: [],
    moved: [],
    brands: [],
    stopped: [],
  };
  const services = ({ service }: ConnectRouter) => {
    signedIn(service, me);
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, {
          setupFinished: true,
          features: [Feature.Customers, Feature.Resellers],
        }),
    });
    service(CustomerService, {
      listCustomers: ({ resellerId }) => {
        asked.lists.push(`customers ${resellerId}`);
        return create(ListCustomersResponseSchema, {
          customers: customers.filter((c) => resellerId === "" || c.resellerId === resellerId),
        });
      },
      createCustomer: (req) => {
        asked.customers.push(req);
        return create(CreateCustomerResponseSchema, {});
      },
      moveProject: (req) => {
        asked.moved.push(req);
        return create(MoveProjectResponseSchema, {});
      },
    });
    service(HostingService, {
      listAccounts: ({ resellerId }) => {
        asked.lists.push(`accounts ${resellerId}`);
        return create(ListAccountsResponseSchema, { accounts, backedUp: true });
      },
      createAccount: (req) => {
        asked.accounts.push(req);
        return create(CreateAccountResponseSchema, {});
      },
      suspendAccount: (req) => {
        asked.suspended.push(req);
        return create(SuspendAccountResponseSchema, {});
      },
      resumeAccount: (req) => {
        asked.resumed.push(req);
        return create(ResumeAccountResponseSchema, {});
      },
      removeAccount: (req) => {
        asked.removed.push(req);
        return create(RemoveAccountResponseSchema, {});
      },
    });
    service(PlanService, {
      listPlans: ({ resellerId }) => {
        asked.lists.push(`plans ${resellerId}`);
        return create(ListPlansResponseSchema, { plans: resellerId === "" ? plans : own });
      },
      createPlan: (req) => {
        asked.plans.push(req);
        return create(CreatePlanResponseSchema, {});
      },
    });
    service(BrandService, {
      listBrands: ({ resellerId }) => {
        asked.lists.push(`brands ${resellerId}`);
        const first = create(BrandSchema, { id: "b0", first: true, host: "panel.example.com" });
        return create(ListBrandsResponseSchema, {
          brands: resellerId === "" ? [first, ...brands] : brands,
          addresses: ["203.0.113.5", "2001:db8::5"],
        });
      },
      createBrand: (req) => {
        asked.brands.push(req);
        return create(CreateBrandResponseSchema, {});
      },
    });
    service(PlaceService, {});
    service(PeopleService, {});
    service(BackupService, {
      listRemovedProjects: () => create(ListRemovedProjectsResponseSchema, {}),
    });
    service(ResellerService, {
      readReseller: () => {
        const plan = create(ResellerPlanSchema, { ...agencyPlan, ownBrand });
        const reseller = create(ResellerSchema, { ...agency, plan, stops, sold });
        return create(ReadResellerResponseSchema, { reseller, largest: medium });
      },
      listResellers: () => create(ListResellersResponseSchema, { resellers: [agency] }),
      listResellerPlans: () => create(ListResellerPlansResponseSchema, { plans: resellerPlans }),
      saveResellerPlan: (req) => {
        asked.resellerPlans.push(req);
        return create(SaveResellerPlanResponseSchema, {});
      },
      makeReseller: (req) => {
        asked.made.push(req);
        return create(MakeResellerResponseSchema, {});
      },
      setResellerPlan: (req) => {
        asked.set.push(req);
        return create(SetResellerPlanResponseSchema, {});
      },
      stopReseller: ({ id, reason }) => {
        asked.stopped.push(`${id}: ${reason}`);
        return {};
      },
      letResellerGoOn: ({ id }) => {
        asked.stopped.push(`${id} goes on`);
        return {};
      },
      suspendTheirProjects: ({ id, reason }) => {
        asked.stopped.push(`below ${id}: ${reason}`);
        return {};
      },
      letTheirProjectsGoOn: ({ id }) => {
        asked.stopped.push(`below ${id} goes on`);
        return {};
      },
      endReseller: ({ id }) => {
        asked.ended.push(id);
        return create(EndResellerResponseSchema, {});
      },
      giveCustomers: (req) => {
        asked.given.push(req);
        return create(GiveCustomersResponseSchema, {
          customers: req.customerIds.map((id, i) => ({
            id,
            name: customers.find((c) => c.id === id)?.name ?? id,
            problem: i > 0 ? problem : "",
          })),
        });
      },
      giveToReseller: (req) => {
        asked.projects.push(req);
        return create(GiveToResellerResponseSchema, {
          projects: req.projectIds.map((id) => ({ id, name: id, problem })),
        });
      },
    });
  };
  const view = renderWithApi(
    <StepUpProvider>
      <Known>{ui}</Known>
    </StepUpProvider>,
    createRouterTransport(services),
  );
  return { asked, view };
}

/** The console shows its pages once it knows who is there. */
function Known({ children }: { children: ReactNode }) {
  return useCurrentUser().data ? children : null;
}

const reseller = (id: string) => <PartOfCustomer id={id} part="reseller" myId="me" />;
const projects = (id: string) => <PartOfCustomer id={id} part="projects" myId="me" />;

describe("what a reseller's people see", () => {
  it("says what they have of what they may have, and what comes next", async () => {
    const { view } = show(<ResellerOverview />, { me: rosa });
    expect(await screen.findByRole("heading", { name: "Rosas Agency" })).toBeVisible();
    expect(await screen.findByText("1 of 10")).toBeVisible();
    expect(screen.getByText("2 of 2")).toBeVisible();
    expect(screen.getByText("All of it")).toBeVisible();
    expect(screen.getByText("20 GiB of 100 GiB")).toBeVisible();
    expect(screen.getByText(describePlan({ limits: medium }))).toBeVisible();
    expect(screen.getByRole("link", { name: "Make a plan" })).toBeVisible();
    expect(screen.queryByRole("link", { name: "Add a customer" })).toBeNull();
    expect(document.body).not.toHaveTextContent("Medium");
    await expectAccessible(view.container);
  });

  it("lists their customers, and adds one to them", async () => {
    const { asked } = show(<Customers />, { me: rosa });
    const list = await screen.findByRole("table", { name: "Customers" });
    expect(within(list).getAllByRole("rowheader")).toHaveLength(1);
    expect(asked.lists).toContain("customers agency");
    expect(asked.lists).not.toContain("customers ");
    expect(screen.queryByRole("button", { name: /^Give some/ })).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "New customer" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Cafe" } });
    fireEvent.change(screen.getByLabelText("Owner's email address"), {
      target: { value: "c@example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add customer" }));
    await waitFor(() => expect(asked.customers).toHaveLength(1));
    expect(asked.customers[0]).toMatchObject({ name: "Cafe", resellerId: "agency", brandId: "" });
  });

  it("makes plans that are no more than the largest project", async () => {
    const { asked } = show(<PlanList canManage />, { me: rosa });
    fireEvent.click(await screen.findByRole("button", { name: "Start with Small, Medium, Large" }));
    await waitFor(() => expect(asked.plans).toHaveLength(3));
    const most = (i: number, kind: LimitKind) =>
      asked.plans[i]?.limits.find((l) => l.kind === kind)?.most;
    expect(asked.plans.map((p) => p.resellerId)).toEqual(["agency", "agency", "agency"]);
    expect(most(0, LimitKind.SITES)).toBe(1n);
    // The large one is cut to what they may give.
    expect(most(2, LimitKind.SITES)).toBe(5n);
    expect(most(2, LimitKind.MEMORY)).toBe(2n * GiB);

    // And a new one says how much that is.
    const form = screen.getByRole("form", { name: "New plan" });
    expect(within(form).getByLabelText("Sites")).toHaveAccessibleDescription(/At most 5\./);
    expect(within(form).getByLabelText("Sites")).toBeRequired();
    expect(within(form).getByLabelText("Mail straight to other servers")).toBeDisabled();
    expect(asked.lists).not.toContain("plans ");
  });

  it("gives a customer a project with a plan of theirs", async () => {
    const own = [create(PlanSchema, { id: "own1", name: "Shop", limits: medium })];
    const { asked } = show(projects("bakery"), { me: rosa, own });
    fireEvent.change(await screen.findByLabelText("New project"), { target: { value: "blog" } });
    const plan = screen.getByLabelText("Plan");
    expect(
      within(plan)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Shop"]);
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(asked.accounts).toHaveLength(1));
    expect(asked.accounts[0]).toMatchObject({ name: "blog", customerId: "bakery", planId: "own1" });
  });

  it("does not show on a customer's page what the host sells, and to whom", async () => {
    const { view } = show(<OneCustomer id="bakery" myId="me" />, { me: rosa });
    expect(await screen.findByRole("link", { name: /^Places for projects/ })).toBeVisible();
    expect(screen.queryByText(/sell in turn/)).toBeNull();
    expect(screen.queryByText("How the panel looks for them")).toBeNull();
    expect(screen.queryByRole("button", { name: /^Look closer/ })).toBeNull();
    view.unmount();
    // And not with the address of such a part, either.
    show(reseller("bakery"), { me: rosa });
    expect(await screen.findByText("Your role does not include this.")).toBeVisible();
  });

  it("asks for a plan before the first project", async () => {
    show(projects("bakery"), { me: rosa });
    expect(await screen.findByRole("link", { name: "make a plan" })).toBeVisible();
    expect(screen.queryByLabelText("New project")).toBeNull();
  });

  it("shows projects without the server, and suspends and removes with what is theirs to decide", async () => {
    const { asked } = show(<AccountList canManage />, { me: rosa });
    const list = await screen.findByRole("list", { name: "Projects" });
    expect(list).not.toHaveTextContent("UID");
    expect(list).not.toHaveTextContent("No server");
    expect(within(list).getByRole("link", { name: "shop" })).toHaveAttribute(
      "href",
      "/panel/projects/a1",
    );
    fireEvent.click(screen.getByRole("button", { name: "Suspend shop" }));
    fireEvent.change(screen.getByLabelText("Why"), { target: { value: "The bill is open." } });
    const form = screen.getByRole("form", { name: "Suspend shop" });
    fireEvent.click(within(form).getByRole("button", { name: "Suspend shop" }));
    await waitFor(() => expect(asked.suspended).toHaveLength(1));

    fireEvent.click(await screen.findByRole("button", { name: "Remove shop" }));
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.getByText(/Its backups stay for 30 days/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    await waitFor(() => expect(asked.removed).toHaveLength(1));
    expect(asked.removed[0]).toMatchObject({ skipLastBackup: false, deleteBackups: false });
  });
});

describe("two sides that can suspend", () => {
  const stopped = (...kinds: SuspensionKind[]) => {
    const reasons = kinds.map((kind) => ({ kind, reason: `Because of ${kind}.` }));
    const suspension = create(SuspensionSchema, { reason: "x", reasons });
    return [create(AccountSchema, { ...shop, suspension })];
  };
  const { STAFF, RESELLER } = SuspensionKind;

  it("lets each side lift only what is theirs", async () => {
    const byReseller = show(<AccountList canManage />, { accounts: stopped(RESELLER) });
    expect(await screen.findByRole("button", { name: "Suspend shop" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Let it go on: shop" })).toBeNull();
    byReseller.view.unmount();

    const byHost = show(<AccountList canManage />, { me: rosa, accounts: stopped(STAFF) });
    expect(await screen.findByRole("button", { name: "Suspend shop" })).toBeVisible();
    byHost.view.unmount();

    const { asked } = show(<AccountList canManage />, {
      me: rosa,
      accounts: stopped(STAFF, RESELLER),
    });
    fireEvent.click(await screen.findByRole("button", { name: "Let it go on: shop" }));
    const form = screen.getByRole("form", { name: "Let shop go on" });
    expect(form).toHaveTextContent(
      "Your host has a reason of their own: until they let that go on",
    );
    expect(form).not.toHaveTextContent("run again as before");
    fireEvent.click(within(form).getByRole("button", { name: "Let shop go on" }));
    await waitFor(() => expect(asked.resumed).toHaveLength(1));
  });
});

describe("resellers, for the staff", () => {
  it("lists them, and makes a plan for them", async () => {
    const { asked, view } = show(
      <>
        <Resellers />
        <ResellerPlans canManage />
      </>,
    );
    const list = await screen.findByRole("list", { name: "Resellers" });
    expect(list).toHaveTextContent("Rosas Agency");
    expect(list).toHaveTextContent("2 of 2");
    const form = await screen.findByRole("form", { name: "New plan for resellers" });
    await expectAccessible(view.container);
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Small agency" } });
    fireEvent.change(within(form).getByLabelText("Customers"), { target: { value: "0" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create plan" }));
    expect(await within(form).findByText(/Customers must be a whole number/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Customers"), { target: { value: "5" } });
    fireEvent.change(within(form).getByLabelText("Projects"), { target: { value: "" } });
    fireEvent.change(within(form).getByLabelText("Disk space (GiB)"), { target: { value: "1.5" } });
    fireEvent.change(within(form).getByLabelText("The largest project that they can make"), {
      target: { value: "p1" },
    });
    fireEvent.click(within(form).getByLabelText("They may promise more disk space than that"));
    fireEvent.click(within(form).getByRole("button", { name: "Create plan" }));
    await waitFor(() => expect(asked.resellerPlans).toHaveLength(1));
    expect(asked.resellerPlans[0]?.plan).toMatchObject({
      id: "",
      name: "Small agency",
      customers: 5,
      diskBytes: 1536n * 1024n * 1024n,
      promiseMore: true,
      largestPlanId: "p1",
      ownBrand: false,
    });
    expect(asked.resellerPlans[0]?.plan?.projects).toBeUndefined();
  });

  it("warns before the largest project of a plan in use changes", async () => {
    show(<ResellerPlans canManage />);
    fireEvent.click(await screen.findByRole("button", { name: "Change Agency" }));
    const form = screen.getByRole("form", { name: "Change Agency" });
    expect(form).not.toHaveTextContent("One reseller has this plan");
    fireEvent.change(within(form).getByLabelText("The largest project that they can make"), {
      target: { value: "p0" },
    });
    expect(form).toHaveTextContent("get no more than Small from now on");
    // One that somebody has cannot go.
    expect(screen.queryByRole("button", { name: "Remove Agency" })).toBeNull();
  });

  it("makes a customer a reseller, or gives them to one", async () => {
    const { asked } = show(reseller("bikes"));
    fireEvent.click(await screen.findByRole("button", { name: "Make Berts Bikes a reseller" }));
    await waitFor(() => expect(asked.made).toHaveLength(1));
    expect(asked.made[0]).toMatchObject({ customerId: "bikes", planId: "rp1" });
    const form = await screen.findByRole("form", { name: "Give them to a reseller" });
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "agency" } });
    expect(form).toHaveTextContent("Whoever has products, orders or open bills with you stays");
    fireEvent.click(within(form).getByRole("button", { name: "Give Berts Bikes to them" }));
    await waitFor(() => expect(asked.given).toHaveLength(1));
    expect(asked.given[0]).toMatchObject({ customerIds: ["bikes"], resellerId: "agency" });
  });

  it("has the reseller's plans for a project of a customer of theirs", async () => {
    const { asked } = show(projects("bakery"));
    await waitFor(() => expect(asked.lists).toContain("plans agency"));
  });

  it("shows who looks after a customer, and takes them over", async () => {
    const { asked } = show(reseller("bakery"));
    expect(await screen.findByRole("link", { name: "Go to Rosas Agency" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Take them over…" }));
    fireEvent.click(screen.getByRole("button", { name: "Take Annas Bakery over" }));
    await waitFor(() => expect(asked.given).toHaveLength(1));
    expect(asked.given[0]).toMatchObject({ customerIds: ["bakery"], resellerId: "" });
  });

  it("gives a reseller another plan, and ends one only without customers", async () => {
    const other = create(ResellerPlanSchema, { ...agencyPlan, id: "rp2", name: "More" });
    const { asked } = show(reseller("agency"), { resellerPlans: [agencyPlan, other] });
    expect(await screen.findByText("1 of 10")).toBeVisible();
    fireEvent.change(await screen.findByLabelText("Another plan"), { target: { value: "rp2" } });
    fireEvent.click(screen.getByRole("button", { name: "Give them this plan" }));
    await waitFor(() => expect(asked.set).toHaveLength(1));
    expect(asked.set[0]).toMatchObject({ id: "agency", planId: "rp2" });
    expect(screen.getByText(/They are a reseller as long as they have customers/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "No longer a reseller…" })).toBeNull();
  });

  it("leaves plan and end to the product by which they are a reseller", async () => {
    const other = create(ResellerPlanSchema, { ...agencyPlan, id: "rp2", name: "More" });
    show(reseller("agency"), { resellerPlans: [agencyPlan, other], sold: true });
    expect(await screen.findByText(/^They are a reseller by a product\./)).toBeVisible();
    expect(screen.queryByLabelText("Another plan")).toBeNull();
    expect(screen.queryByText(/They are a reseller as long as they have customers/)).toBeNull();
    expect(screen.getByRole("button", { name: "Stop them…" })).toBeVisible();
  });

  it("lets somebody go on whose product has ended", async () => {
    const ended = create(ResellerStopSchema, {
      kind: ResellerStopKind.ENDED,
      reason: "Your contract as a reseller has ended.",
    });
    const { asked } = show(reseller("agency"), { stops: [ended] });
    expect(await screen.findByText("Your contract as a reseller has ended.")).toBeVisible();
    // The same plan, too: it is without a product then.
    fireEvent.change(await screen.findByLabelText("Another plan"), { target: { value: "rp1" } });
    expect(screen.getByText(/^Then they are a reseller without a product/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Give them this plan" }));
    await waitFor(() => expect(asked.set).toHaveLength(1));
    expect(asked.set[0]).toMatchObject({ id: "agency", planId: "rp1" });
  });

  it("gives several customers to somebody, and says who stayed and why", async () => {
    const { asked, view } = show(<Customers />, {
      problem: "they have open bills, or credit: settle that first",
    });
    const list = await screen.findByRole("table", { name: "Customers" });
    expect(list).toHaveTextContent("· With Rosas Agency");
    expect(list).toHaveTextContent("· Reseller");
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "yours" } });
    expect(within(list).getAllByRole("rowheader")).toHaveLength(2);
    expect(screen.queryByRole("checkbox")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Give some to a reseller…" }));
    fireEvent.click(screen.getByLabelText("Choose all that are shown"));
    fireEvent.click(screen.getByRole("button", { name: "Give to somebody…" }));
    const form = screen.getByRole("form", { name: "Give customers to somebody" });
    await expectAccessible(view.container);
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "agency" } });
    fireEvent.click(within(form).getByRole("button", { name: "Give 2 customers" }));
    expect(await screen.findByText("One stayed")).toBeVisible();
    expect(screen.getByText(/they have open bills, or credit/)).toBeVisible();
    expect(asked.given[0]?.resellerId).toBe("agency");
    expect(asked.given[0]?.customerIds.toSorted()).toEqual(["agency", "bikes"]);
  });

  it("gives several projects to a customer", async () => {
    const blog = create(AccountSchema, { ...shop, id: "a2", name: "blog" });
    const { asked } = show(<AccountList canManage />, { accounts: [shop, blog] });
    fireEvent.click(await screen.findByLabelText("Choose all that are shown"));
    fireEvent.click(await screen.findByRole("button", { name: "Give to a customer…" }));
    const form = screen.getByRole("form", { name: /to a customer$/ });
    const to = within(form).getByLabelText("To");
    await within(to).findByRole("option", { name: "Annas Bakery, of Rosas Agency" });
    fireEvent.change(to, { target: { value: "bikes" } });
    fireEvent.click(within(form).getByRole("button", { name: /^Give them/ }));
    await waitFor(() => expect(asked.moved).toHaveLength(2));
    expect(asked.moved.map((m) => `${m.projectId} ${m.customerId}`)).toEqual([
      "a1 bikes",
      "a2 bikes",
    ]);
  });
});

describe("resellers of an old server", () => {
  const old = create(GetOldServerResponseSchema, {
    accounts: [
      { user: "rosa", owner: "rosa" },
      { user: "tulips", owner: "rosa", move: { projectId: "t1" } },
      { user: "roses", owner: "rosa", move: { projectId: "r1" } },
      { user: "later", owner: "rosa" },
      { user: "mine", owner: "root", move: { projectId: "m1" } },
    ],
  }) as GetOldServerResponse;
  const project = (id: string, customerId = "") =>
    create(AccountSchema, { ...shop, id, name: id, customerId, customerName: "" });

  it("gives all that a reseller had to the one who it is here", async () => {
    const { asked, view } = show(<OldResellers data={old} />, {
      accounts: [project("t1"), project("r1", "bikes"), project("m1")],
      problem: "",
    });
    const list = await screen.findByRole("list", { name: "Resellers over there" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    expect(list).toHaveTextContent("3 accounts over there, 2 here.");
    fireEvent.change(within(list).getByLabelText("Who rosa is here"), {
      target: { value: "agency" },
    });
    expect(list).toHaveTextContent("One project gets a customer, named after its domain");
    expect(list).toHaveTextContent("One is a customer here already, and goes with all");
    await expectAccessible(view.container);
    fireEvent.click(within(list).getByRole("button", { name: "Give them 2 projects" }));
    await waitFor(() => expect(asked.projects).toHaveLength(1));
    expect(asked.projects[0]).toMatchObject({ projectIds: ["t1"], resellerId: "agency" });
    expect(asked.given[0]).toMatchObject({ customerIds: ["bikes"], resellerId: "agency" });
  });

  it("is not there where nobody was a reseller", () => {
    const { view } = show(
      <OldResellers
        data={create(GetOldServerResponseSchema, { accounts: [{ user: "mine", owner: "root" }] })}
      />,
    );
    expect(view.container).not.toHaveTextContent("Resellers over there");
  });
});

describe("a reseller who is stopped", () => {
  const stop = create(ResellerStopSchema, {
    kind: ResellerStopKind.UNPAID,
    at: timestampFromDate(new Date("2027-01-04T10:00:00Z")),
    reason: "The bill 2026-7 is not paid.",
  });

  it("reads why, and that the sites go on", async () => {
    const { view } = show(<ResellerOverview />, { me: rosa, stops: [stop] });
    expect(await screen.findByText("The bill 2026-7 is not paid.")).toBeVisible();
    expect(screen.getByText(/answer tickets, and change nothing/)).toBeVisible();
    expect(screen.getByText(/sites of your customers are not touched/)).toBeVisible();
    await expectAccessible(view.container);
  });

  it("reads that projects are suspended because of them", async () => {
    show(
      <Stops staff={false} reseller={create(ResellerSchema, { stops: [stop], suspended: 1 })} />,
    );
    expect(await screen.findByText(/suspended 1 project of your customers/)).toBeVisible();
    expect(screen.queryByText(/not touched/)).toBeNull();
  });

  it("is stopped by the staff, with a reason", async () => {
    const { asked } = show(<StopReseller reseller={agency} onChange={async () => undefined} />);
    fireEvent.click(await screen.findByRole("button", { name: "Stop them…" }));
    const form = screen.getByRole("form", { name: "Stop Rosas Agency" });
    expect(form).toHaveTextContent("The projects of their customers go on.");
    const button = within(form).getByRole("button", { name: "Stop Rosas Agency" });
    expect(button).toBeDisabled();
    fireEvent.change(within(form).getByLabelText("Why"), { target: { value: "Call us." } });
    fireEvent.click(button);
    await waitFor(() => expect(asked.stopped).toEqual(["agency: Call us."]));
    // As long as nobody stopped them, their customers are no matter.
    expect(screen.queryByRole("button", { name: /Suspend the projects/ })).toBeNull();
  });

  it("has the projects of all customers suspended with one click, which says how many sites", async () => {
    const reseller = create(ResellerSchema, {
      ...agency,
      customers: 12,
      projects: 15,
      sites: 23,
      stops: [stop],
    });
    const { asked, view } = show(
      <StopReseller reseller={reseller} onChange={async () => undefined} />,
    );
    fireEvent.click(await screen.findByRole("button", { name: /Suspend the projects of their/ }));
    const form = screen.getByRole("form", { name: "Suspend the projects below Rosas Agency" });
    expect(form).toHaveTextContent("This stops 23 sites of 12 customers");
    await expectAccessible(view.container);
    fireEvent.change(within(form).getByLabelText("Why"), { target: { value: "Ask Rosa." } });
    fireEvent.click(within(form).getByRole("button", { name: "Suspend 15 projects" }));
    await waitFor(() => expect(asked.stopped).toEqual(["below agency: Ask Rosa."]));
  });

  it("goes on, and so do the projects", async () => {
    const reseller = create(ResellerSchema, {
      ...agency,
      projects: 15,
      suspended: 15,
      stops: [{ ...stop, kind: ResellerStopKind.STAFF, by: "Olive" }],
    });
    const { asked } = show(<StopReseller reseller={reseller} onChange={async () => undefined} />);
    expect(await screen.findByText(/by Olive/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Suspend the projects/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Let these projects go on" }));
    await waitFor(() => expect(asked.stopped).toEqual(["below agency goes on"]));
    fireEvent.click(screen.getByRole("button", { name: "Let them go on" }));
    await waitFor(() => expect(asked.stopped).toContain("agency goes on"));
  });
});

describe("a name of their own", () => {
  const brand = create(BrandSchema, {
    id: "b1",
    name: "Rosa Hosting",
    host: "panel.rosa.example",
    url: "https://panel.rosa.example",
    leadsHere: true,
    customers: 1,
    people: 2,
    resellerId: "agency",
    resellerName: "Rosas Agency",
  });

  it("is made once its address leads here, and all their customers go there", async () => {
    const { asked, view } = show(<Brands />, { me: rosa, ownBrand: true });
    const form = await screen.findByRole("form", { name: "A name of your own" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Rosa Hosting" } });
    fireEvent.change(within(form).getByLabelText("Address of its panel"), {
      target: { value: "panel.rosa.example" },
    });
    const records = within(form).getByRole("list", { name: "Records to enter" });
    expect(records).toHaveTextContent("panel.rosa.example A 203.0.113.5");
    expect(records).toHaveTextContent("panel.rosa.example AAAA 2001:db8::5");
    expect(form).toHaveTextContent("All your customers go there at once");
    await expectAccessible(view.container);
    fireEvent.click(within(form).getByRole("button", { name: "Add it" }));
    await waitFor(() => expect(asked.brands).toHaveLength(1));
    expect(asked.brands[0]).toMatchObject({
      name: "Rosa Hosting",
      host: "panel.rosa.example",
      resellerId: "agency",
    });
    expect(asked.lists).toContain("brands agency");
    expect(asked.lists).not.toContain("brands ");
  });

  it("is asked of the host where the plan has none", async () => {
    show(<Brands />, { me: rosa });
    expect(await screen.findByText(/ask your host for it/)).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
  });

  it("speaks of the host, and has no shop", async () => {
    show(<Brands />, { me: rosa, ownBrand: true, brands: [brand] });
    expect(await screen.findByRole("heading", { name: "Rosa Hosting" })).toBeVisible();
    expect(screen.getByText(/the address that those of your host come from/)).toBeVisible();
    expect(screen.getByText(/have your host’s names/)).toBeVisible();
    expect(screen.queryByRole("switch", { name: /shop/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Add a brand/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Remove… Rosa Hosting" }));
    expect(screen.getByText(/by your host’s name again/)).toBeVisible();
  });

  it("is no choice for customers of the host's", async () => {
    show(<Customers />, { brands: [brand] });
    fireEvent.click(await screen.findByRole("button", { name: "New customer" }));
    await screen.findByLabelText("Owner's email address");
    expect(screen.queryByLabelText("Brand")).toBeNull();
  });
});

describe("words and numbers", () => {
  it("describes plans for resellers", () => {
    expect(describeResellerPlan(agencyPlan)).toBe(
      "10 customers · 2 projects · 100 GiB of disk space together · no project above Medium",
    );
    expect(describeResellerPlan(create(ResellerPlanSchema, { ownBrand: true }))).toBe(
      "Any number of customers · any number of projects · as much disk space as there is · a name of their own",
    );
  });

  it("cuts limits to a ceiling", () => {
    const { SITES, DOMAINS, SSH } = LimitKind;
    const of = (...l: [LimitKind, bigint | undefined][]) =>
      l.map(([kind, most]) => ({ kind, most })) as Parameters<typeof inside>[0];
    const cut = inside(
      of([SITES, undefined], [DOMAINS, 3n], [SSH, undefined]),
      of([SITES, 5n], [DOMAINS, 9n], [SSH, undefined]),
    );
    expect(cut.map((l) => `${l.kind} ${l.most}`)).toEqual([
      `${SITES} 5`,
      `${DOMAINS} 3`,
      `${SSH} undefined`,
    ]);
  });
});
