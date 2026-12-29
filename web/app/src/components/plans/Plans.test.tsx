// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  type CreatePlanRequest,
  CreatePlanResponseSchema,
  CustomerService,
  ExcessSchema,
  GetInstallationResponseSchema,
  HostingService,
  LimitKind,
  LimitsSchema,
  ListAccountsResponseSchema,
  ListCustomersResponseSchema,
  ListPlansResponseSchema,
  type Plan,
  PlanSchema,
  PlanService,
  PreviewPlanResponseSchema,
  ProjectLimitSchema,
  ProjectLimitsSchema,
  ReadProjectLimitsResponseSchema,
  RemovePlanResponseSchema,
  ServerSchema,
  type SetProjectLimitsRequest,
  SetProjectLimitsResponseSchema,
  SetupService,
  type UpdatePlanRequest,
  UpdatePlanResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { limitKinds, starterPlans } from "../../lib/plans.ts";
import { CustomerPage } from "../customers/CustomerPage.tsx";
import { AccountList } from "../hosting/AccountList.tsx";
import { CreateAccount } from "../hosting/CreateAccount.tsx";
import { NewProject } from "../panel/NewProject.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { PlanList } from "./PlanList.tsx";

const planOf = (i: number, projects = 0): Plan => {
  const { name, description, limits } = starterPlans[i] ?? {
    name: "",
    description: "",
    limits: [],
  };
  return create(PlanSchema, { id: `p${i}`, name, description, limits, projects });
};

const shop = create(AccountSchema, {
  id: "a1",
  name: "shop",
  uid: 100000,
  home: "/home/shop",
  nodeId: "n1",
  nodeName: "web-1",
  planId: "p0",
  planName: "Small",
  limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 }),
  state: AccountState.READY,
});

function server({
  plans = [planOf(0, 2), planOf(1)],
  on = {},
  excess = false,
  own = [LimitKind.SITES],
  planId = "p0",
}: {
  plans?: Plan[];
  excess?: boolean;
  own?: LimitKind[];
  planId?: string;
  on?: {
    create?: (r: CreatePlanRequest) => void;
    update?: (r: UpdatePlanRequest) => void;
    remove?: (id: string) => void;
    set?: (r: SetProjectLimitsRequest) => void;
    account?: (r: CreateAccountRequest) => void;
  };
} = {}) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: ["plans.read", "plans.manage"] });
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["customers"] }),
    });
    service(CustomerService, {
      listCustomers: () =>
        create(ListCustomersResponseSchema, { customers: [{ id: "c1", name: "Annas Bakery" }] }),
    });
    service(HostingService, {
      listAccounts: () =>
        create(ListAccountsResponseSchema, {
          accounts: [shop],
          servers: [create(ServerSchema, { id: "n1", name: "web-1", online: true })],
          defaultLimits: shop.limits,
        }),
      createAccount: (req) => {
        on.account?.(req);
        return create(CreateAccountResponseSchema, { account: shop });
      },
    });
    service(PlanService, {
      listPlans: () => create(ListPlansResponseSchema, { plans }),
      createPlan: (req) => {
        if (plans.some((p) => p.name === req.name)) {
          throw new ConnectError("there is a plan with this name", Code.AlreadyExists);
        }
        on.create?.(req);
        plans = [...plans, create(PlanSchema, { ...req, $typeName: undefined, id: req.name })];
        return create(CreatePlanResponseSchema, {});
      },
      previewPlan: () =>
        create(PreviewPlanResponseSchema, {
          excesses: excess
            ? [
                create(ExcessSchema, {
                  projectId: "a1",
                  projectName: "shop",
                  kind: LimitKind.DISK_SPACE,
                  used: 6n << 30n,
                  most: 5n << 30n,
                }),
              ]
            : [],
        }),
      updatePlan: (req) => {
        on.update?.(req);
        return create(UpdatePlanResponseSchema, {});
      },
      removePlan: (req) => {
        on.remove?.(req.id);
        plans = plans.filter((p) => p.id !== req.id);
        return create(RemovePlanResponseSchema, {});
      },
      readProjectLimits: () =>
        create(ReadProjectLimitsResponseSchema, {
          limits: create(ProjectLimitsSchema, {
            planId,
            limits: limitKinds.map(({ kind }) =>
              create(ProjectLimitSchema, {
                kind,
                own: own.includes(kind),
                // Two of them by an extra, which is no part of the exception.
                extra: own.includes(kind) ? 2n : 0n,
                most: own.includes(kind)
                  ? 5n
                  : starterPlans[0]?.limits.find((l) => l.kind === kind)?.most,
              }),
            ),
          }),
        }),
      setProjectLimits: (req) => {
        on.set?.(req);
        return create(SetProjectLimitsResponseSchema, {});
      },
    });
  });
}

const limitsOf = (limits: { kind: LimitKind; most?: bigint }[] = []) =>
  Object.fromEntries(limits.map((l) => [l.kind, l.most]));

describe("PlanList", () => {
  it("offers three plans to begin with", async () => {
    const onCreate = vi.fn();
    const { container } = renderWithApi(
      <PlanList canManage />,
      server({ plans: [], on: { create: onCreate } }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Start with Small, Medium, Large" }));
    const list = await screen.findByRole("list", { name: "Plans" });
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(3));
    expect(onCreate).toHaveBeenCalledTimes(3);
    expect(within(list).getByText(/^1 CPU · 1 GiB memory · 10 GiB disk space/)).toBeVisible();
    await expectAccessible(container);
  });

  it("makes a plan, with all kinds of limits", async () => {
    const onCreate = vi.fn();
    renderWithApi(<PlanList canManage />, server({ on: { create: onCreate } }));
    const form = within(await screen.findByRole("form", { name: "New plan" }));
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Shops" } });
    fireEvent.change(form.getByLabelText("Memory (MiB)"), { target: { value: "" } });
    fireEvent.click(form.getByRole("button", { name: "Create plan" }));
    expect(
      await form.findByText("Memory must be a whole number from 128 to 262,144."),
    ).toBeVisible();
    fireEvent.change(form.getByLabelText("Memory (MiB)"), { target: { value: "2048" } });
    fireEvent.change(form.getByLabelText("Sites"), { target: { value: "" } });
    fireEvent.change(form.getByLabelText("SSH and the terminal"), { target: { value: "no" } });
    fireEvent.click(form.getByRole("button", { name: "Create plan" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    const req = onCreate.mock.calls[0]?.[0] as CreatePlanRequest;
    expect(req.limits).toHaveLength(limitKinds.length);
    expect(limitsOf(req.limits)).toMatchObject({
      [LimitKind.MEMORY]: 2n << 30n,
      [LimitKind.SITES]: undefined,
      [LimitKind.SSH]: 0n,
      [LimitKind.CONTAINER_APPS]: 0n,
    });
  });

  it("says who has more before a plan changes", async () => {
    const onUpdate = vi.fn();
    const { container } = renderWithApi(
      <PlanList canManage />,
      server({ excess: true, on: { update: onUpdate } }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Change Small" }));
    const form = within(screen.getByRole("form", { name: "Change Small" }));
    expect(
      form.getByText(/2 projects have this plan. A change holds for all of them/),
    ).toBeVisible();
    fireEvent.change(form.getByLabelText("Disk space (GiB)"), { target: { value: "5" } });
    fireEvent.click(form.getByRole("button", { name: "Save plan" }));
    const over = await form.findByRole("list", { name: "Projects with more" });
    expect(over).toHaveTextContent("shop: Disk space, 6 GiB of 5 GiB");
    expect(onUpdate).not.toHaveBeenCalled();
    await expectAccessible(container);
    // Another change asks again.
    fireEvent.change(form.getByLabelText("Disk space (GiB)"), { target: { value: "5.5" } });
    expect(form.queryByRole("list", { name: "Projects with more" })).toBeNull();
    fireEvent.click(form.getByRole("button", { name: "Save plan" }));
    fireEvent.click(await form.findByRole("button", { name: "Save all the same" }));
    await waitFor(() => expect(onUpdate).toHaveBeenCalledTimes(1));
    expect(limitsOf(onUpdate.mock.calls[0]?.[0].limits)[LimitKind.DISK_SPACE]).toBe(5632n << 20n);
    await waitFor(() => expect(screen.queryByRole("form", { name: "Change Small" })).toBeNull());
  });

  it("removes a plan that no project has", async () => {
    const onRemove = vi.fn();
    renderWithApi(<PlanList canManage />, server({ on: { remove: onRemove } }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove Medium" }));
    expect(screen.queryByRole("button", { name: "Remove Small" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Remove Medium" }));
    await waitFor(() => expect(onRemove).toHaveBeenCalledWith("p1"));
    await waitFor(() => expect(screen.queryByText("Medium")).toBeNull());
  });

  it("only shows them to those who may not change them", async () => {
    renderWithApi(<PlanList canManage={false} />, server());
    expect(await screen.findByText("Small")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("form")).toBeNull();
  });
});

describe("a project's plan", () => {
  const list = (transport: ReturnType<typeof server>) =>
    renderWithApi(
      <StepUpProvider>
        <AccountList canManage />
      </StepUpProvider>,
      transport,
    );
  const open = async () => {
    expect(await screen.findByText(/^Plan Small: 1 CPU/)).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Change the limits of shop" }));
    return within(await screen.findByRole("form", { name: "Limits of shop" }));
  };

  it("has exceptions", async () => {
    const onSet = vi.fn();
    const { container } = list(server({ on: { set: onSet } }));
    const form = await open();
    expect(form.getByLabelText("Plan")).toHaveValue("p0");
    expect(form.getByLabelText("Sites")).toHaveValue(3);
    expect(form.getByText("The plan says: 1. Empty for no limit.")).toBeVisible();
    expect(form.queryByLabelText("Databases")).toBeNull();
    const add = form.getByLabelText("Add an exception");
    expect(within(add).queryByRole("option", { name: "Sites" })).toBeNull();
    fireEvent.change(add, { target: { value: String(LimitKind.DATABASES) } });
    expect(form.getByLabelText("Databases")).toHaveValue(2);
    fireEvent.change(form.getByLabelText("Databases"), { target: { value: "" } });
    fireEvent.click(form.getByRole("button", { name: "As the plan says: Sites" }));
    expect(form.queryByLabelText("Sites")).toBeNull();
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(onSet).toHaveBeenCalledTimes(1));
    const req = onSet.mock.calls[0]?.[0] as SetProjectLimitsRequest;
    expect([req.projectId, req.planId, limitsOf(req.limits)]).toEqual([
      "a1",
      "p0",
      { [LimitKind.DATABASES]: undefined },
    ]);
  });

  it("can be changed for limits of its own, and for another plan", async () => {
    const onSet = vi.fn();
    list(server({ on: { set: onSet } }));
    let form = await open();
    fireEvent.change(form.getByLabelText("Plan"), { target: { value: "" } });
    // They begin with what it may have now.
    expect(form.getByLabelText("Sites")).toHaveValue(3);
    expect(form.getByLabelText("Memory (MiB)")).toHaveValue(1024);
    fireEvent.click(form.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(onSet).toHaveBeenCalledTimes(1));
    expect(onSet.mock.calls[0]?.[0].planId).toBe("");
    expect(onSet.mock.calls[0]?.[0].limits).toHaveLength(limitKinds.length);

    await waitFor(() => expect(screen.queryByRole("form", { name: "Limits of shop" })).toBeNull());
    form = await open();
    fireEvent.change(form.getByLabelText("Plan"), { target: { value: "p1" } });
    fireEvent.click(form.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(onSet).toHaveBeenCalledTimes(2));
    expect(onSet.mock.calls[1]?.[0].planId).toBe("p1");
    expect(limitsOf(onSet.mock.calls[1]?.[0].limits)).toEqual({ [LimitKind.SITES]: 3n });
  });

  it("is chosen wherever a project is made", async () => {
    const onCreate = vi.fn();
    const inPanel = renderWithApi(<NewProject />, server({ on: { account: onCreate } }));
    fireEvent.change(await screen.findByLabelText("Plan"), { target: { value: "p1" } });
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "one" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    inPanel.unmount();

    renderWithApi(
      <StepUpProvider>
        <CustomerPage
          id="c1"
          canManage
          canManagePeople
          canManagePrograms={false}
          canManageProjects
          canManageBrands
          myId="u1"
        />
      </StepUpProvider>,
      server({ on: { account: onCreate } }),
    );
    expect(await screen.findByLabelText("Plan")).toHaveValue("p0");
    fireEvent.change(screen.getByLabelText("New project"), { target: { value: "two" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(2));
    expect(onCreate.mock.calls.map(([r]) => [r.name, r.customerId, r.planId])).toEqual([
      ["one", "", "p1"],
      ["two", "c1", "p0"],
    ]);
  });

  it("is chosen for a new account", async () => {
    const onCreate = vi.fn();
    renderWithApi(<CreateAccount />, server({ on: { account: onCreate } }));
    const plan = await screen.findByLabelText("Plan");
    expect(plan).toHaveValue("p0");
    expect(screen.queryByLabelText("Memory (MiB)")).toBeNull();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "blog" } });
    fireEvent.change(plan, { target: { value: "p1" } });
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    expect(onCreate.mock.calls[0]?.[0].planId).toBe("p1");
    expect(onCreate.mock.calls[0]?.[0].limits).toBeUndefined();

    fireEvent.change(plan, { target: { value: "" } });
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "own" } });
    fireEvent.change(await screen.findByLabelText("Memory (MiB)"), { target: { value: "512" } });
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(2));
    expect(onCreate.mock.calls[1]?.[0].planId).toBe("");
    expect(onCreate.mock.calls[1]?.[0].limits.memoryBytes).toBe(512n << 20n);
  });
});
