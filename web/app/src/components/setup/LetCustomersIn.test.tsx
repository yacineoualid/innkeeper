// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  HostingService,
  ListAccountsResponseSchema,
  ListPlansResponseSchema,
  PlanService,
  Profile,
  ReadProjectLimitsResponseSchema,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { LetCustomersIn } from "./LetCustomersIn.tsx";

const GiB = 1024n ** 3n;

function server(calls: string[], { plans = [] as string[], refuse = false } = {}) {
  const limits = (memoryBytes: bigint) => ({ cpuPercent: 200, memoryBytes, processes: 100 });
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      letCustomersIn: (req) => {
        calls.push(`in ${req.letIn}`);
        if (refuse) {
          throw new ConnectError(
            "remove the customers first: there are 2",
            Code.FailedPrecondition,
          );
        }
        return {};
      },
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, { plans: plans.map((name) => ({ id: name, name })) }),
      createPlan: (req) => {
        calls.push(`plan ${req.name}`);
        return {};
      },
      readProjectLimits: () => create(ReadProjectLimitsResponseSchema, { limits: {} }),
    });
    service(HostingService, {
      listAccounts: () =>
        create(ListAccountsResponseSchema, {
          servers: [{ id: "n1", name: "host1", memoryBytes: 8n * GiB }, { id: "n2" }],
          accounts: [
            { id: "a1", name: "whole", nodeId: "n1", limits: limits(8n * GiB) },
            { id: "a2", name: "part", nodeId: "n1", limits: limits(GiB) },
            { id: "a3", name: "planned", nodeId: "n1", planId: "p", limits: limits(8n * GiB) },
            { id: "a4", name: "unknown", nodeId: "n2", limits: limits(8n * GiB) },
          ],
        }),
    });
  });
}

const button = (name: string) => screen.findByRole("button", { name });

describe("LetCustomersIn", () => {
  it("makes the plans that are not there, then lets customers in", async () => {
    const calls: string[] = [];
    const { container } = renderWithApi(
      <LetCustomersIn profile={Profile.PERSONAL_SERVER} canManage />,
      server(calls, { plans: ["Small"] }),
    );
    fireEvent.click(await button("Let customers in…"));
    expect(screen.getByText(/^Nothing is turned off, and your projects stay/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(await button("Let customers in"));
    await waitFor(() => expect(calls).toEqual(["plan Medium", "plan Large", "in true"]));
  });

  it("shows the projects that may use the whole server, and offers them limits", async () => {
    renderWithApi(<LetCustomersIn profile={Profile.PERSONAL_SHARED} canManage />, server([]));
    expect(await screen.findByText("One project may use the whole server")).toBeVisible();
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
    fireEvent.click(await button("Limits of whole"));
    expect(await screen.findByRole("form", { name: "Limits of whole" })).toBeVisible();
  });

  it("goes back, unless there are customers", async () => {
    const calls: string[] = [];
    renderWithApi(
      <LetCustomersIn profile={Profile.PERSONAL_SHARED} canManage />,
      server(calls, { refuse: true }),
    );
    fireEvent.click(await button("Back to a personal server…"));
    fireEvent.click(await button("Go back"));
    expect(await screen.findByText("Remove the customers first: there are 2.")).toBeVisible();
    expect(calls).toEqual(["in false"]);
  });

  it("offers nothing to who may not, or to a commercial installation", async () => {
    for (const [profile, canManage] of [
      [Profile.PERSONAL_SERVER, false],
      [Profile.COMMERCIAL_SHARED, true],
    ] as const) {
      const { unmount } = renderWithApi(
        <LetCustomersIn profile={profile} canManage={canManage} />,
        server([]),
      );
      expect(screen.queryByRole("button")).toBeNull();
      unmount();
    }
  });
});
