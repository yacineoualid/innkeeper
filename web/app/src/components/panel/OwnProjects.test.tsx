// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  type GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  ListPlacesResponseSchema,
  ListPlansResponseSchema,
  PlaceService,
  PlanService,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { starterPlans } from "../../lib/plans.ts";
import { Places } from "../customers/Places.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { NewInPlaces, RemoveOwnProject } from "./OwnProjects.tsx";

const limits = (i: number) => starterPlans[i]?.limits ?? [];
const owner = {
  customers: [
    { customerId: "c1", name: "Annas Bakery", permissions: ["hosting.read", "projects.make"] },
  ],
};
type Me = MessageInitShape<typeof GetCurrentUserResponseSchema>;

function server(calls: unknown[], me: Me = owner, taken: [number, number] = [2, 0]) {
  let places = [
    { planId: "p0", planName: "Small", limits: limits(0), places: 2, taken: taken[0] },
    { planId: "p1", planName: "Medium", limits: limits(1), places: 1, taken: taken[1] },
  ];
  return createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["customers"] }),
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, {
          plans: starterPlans.map((p, i) => ({ id: `p${i}`, name: p.name, limits: p.limits })),
        }),
    });
    service(PlaceService, {
      listPlaces: () => create(ListPlacesResponseSchema, { places, backedUp: true }),
      setPlaces: (req) => {
        calls.push(req.places.map((p) => `${p.planId} ${p.places}`));
        places = [];
        return {};
      },
      createProject: (req) => {
        calls.push([req.customerId, req.planId, req.name]);
        if (req.name === "taken") throw new ConnectError("it is taken", Code.AlreadyExists);
        return { project: { id: "a9", name: req.name } };
      },
      removeProject: (req) => {
        calls.push({ remove: req.projectId });
        return { waits: true };
      },
      keepProject: (req) => {
        calls.push({ keep: req.projectId });
        return {};
      },
    });
  });
}

describe("NewInPlaces", () => {
  it("makes a project in a free place", async () => {
    const calls: unknown[] = [];
    const { container } = renderWithApi(<NewInPlaces />, server(calls));
    const plan = await screen.findByLabelText("Place");
    // Both places of the small plan are taken.
    expect(within(plan).getAllByRole("option")).toHaveLength(1);
    expect(plan).toHaveTextContent("Medium (1 of 1 free)");
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Bad name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(await screen.findByText(/^Use 3 to 16 lowercase/)).toBeVisible();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "taken" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(await screen.findByText("It is taken.")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "bakery" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(calls.at(-1)).toEqual(["c1", "p1", "bakery"]));
    expect(calls).toHaveLength(2);
  });

  it("says when all places are taken", async () => {
    renderWithApi(<NewInPlaces />, server([], owner, [2, 1]));
    expect(
      await screen.findByText(/^All your places are taken: 2 Small, 1 Medium\./),
    ).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("waits for the transfer of an order", async () => {
    renderWithApi(
      <NewInPlaces />,
      createRouterTransport(({ service }) => {
        signedIn(service, owner);
        service(PlaceService, {
          listPlaces: () =>
            create(ListPlacesResponseSchema, {
              places: [
                {
                  subscriptionId: "s1",
                  productName: "Small hosting",
                  places: 1,
                  waitsForTransfer: true,
                },
              ],
            }),
        });
      }),
    );
    expect(await screen.findByText(/^Your order waits for your transfer\./)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("is only for a customer's owners", async () => {
    const member = {
      customers: [{ customerId: "c1", name: "Annas", permissions: ["hosting.read"] }],
    };
    for (const me of [member, { role: "owner", permissions: ["projects.make"] }]) {
      const { unmount } = renderWithApi(<NewInPlaces />, server([], me));
      await new Promise((r) => setTimeout(r, 30));
      expect(screen.queryByText("New project")).toBeNull();
      unmount();
    }
  });
});

describe("RemoveOwnProject", () => {
  const project = (planId: string, state = AccountState.READY) =>
    create(AccountSchema, {
      id: "a1",
      name: "shop",
      planId,
      state,
      customerId: "c1",
      permissions: ["hosting.read", "projects.make"],
    });
  const show = (p: ReturnType<typeof project>, calls: unknown[]) =>
    renderWithApi(
      <StepUpProvider>
        <RemoveOwnProject project={p} />
      </StepUpProvider>,
      server(calls),
    );

  it("removes a project in a place, after it asked", async () => {
    const calls: unknown[] = [];
    show(project("p0"), calls);
    expect(await screen.findByText(/Your host can bring it back for 30 days/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Remove…" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    await waitFor(() => expect(calls).toEqual([{ remove: "a1" }]));
  });

  it("keeps one that waits for its last backup", async () => {
    const calls: unknown[] = [];
    show(project("p0", AccountState.LAST_BACKUP), calls);
    fireEvent.click(await screen.findByRole("button", { name: "Keep shop" }));
    await waitFor(() => expect(calls).toEqual([{ keep: "a1" }]));
  });

  it("does not offer it for what the host gave besides", async () => {
    show(project("other"), []);
    await new Promise((r) => setTimeout(r, 30));
    expect(screen.queryByText("Remove this project")).toBeNull();
  });
});

describe("Places", () => {
  const customer = {
    $typeName: "innkeeper.customer.v1.Customer" as const,
    id: "c1",
    name: "Annas Bakery",
    projects: 2,
    people: 1,
    owners: [],
    brandId: "",
    resellerId: "",
    sellerId: "",
    reseller: false,
    customers: 0,
  };

  it("sets how many projects a customer may make", async () => {
    const calls: unknown[] = [];
    const staff = { role: "owner", permissions: ["customers.manage", "plans.read"] };
    const { container } = renderWithApi(
      <Places customer={customer} canManage />,
      server(calls, staff),
    );
    expect(await screen.findByLabelText("Small")).toHaveValue(2);
    expect(screen.getByLabelText("Large")).toHaveValue(0);
    expect(screen.getByText(/no container apps · 10 mailboxes · 2 taken$/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("Large"), { target: { value: "1.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save places" }));
    expect(await screen.findByText(/^Places for Large must be a whole number/)).toBeVisible();
    fireEvent.change(screen.getByLabelText("Large"), { target: { value: "3" } });
    fireEvent.change(screen.getByLabelText("Medium"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save places" }));
    await waitFor(() => expect(calls).toEqual([["p0 2", "p1 0", "p2 3"]]));
  });
});
