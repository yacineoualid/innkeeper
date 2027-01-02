// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  GetInstallationResponseSchema,
  GetServerMetricsResponseSchema,
  HostingService,
  LimitKind,
  ListAccountsResponseSchema,
  MonitorService,
  PlanService,
  type ProjectLimitsSchema,
  ReadProjectLimitsResponseSchema,
  SetupService,
} from "@innkeeper/api";
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { describeReached, describeTime, withoutExtras } from "../../lib/plans.ts";
import { describePromise, memoryForProjects, Promised } from "../servers/Promised.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ProjectPlan } from "./ProjectPlan.tsx";

const shop = create(AccountSchema, { id: "a1", name: "shop" });

function show(limits: MessageInitShape<typeof ProjectLimitsSchema>, role = "") {
  return renderWithApi(
    <ProjectPlan project={shop} />,
    createRouterTransport(({ service }) => {
      signedIn(service, { role, permissions: role ? ["projects.manage"] : [] });
      service(PlanService, {
        readProjectLimits: () => create(ReadProjectLimitsResponseSchema, { limits }),
      });
    }),
  );
}

describe("ProjectPlan", () => {
  it("shows a customer what their project has, reached and sent", async () => {
    const { container } = show({
      planId: "p1",
      planName: "Small",
      planDescription: "One site",
      limits: [
        { kind: LimitKind.CPU, most: 100n, used: 50n },
        { kind: LimitKind.MEMORY, most: 1n << 30n, used: 1000n << 20n },
        { kind: LimitKind.SITES, most: 1n, used: 1n },
        { kind: LimitKind.CONTAINER_APPS, most: 0n, used: 0n },
        { kind: LimitKind.JOBS, most: 0n, used: 2n },
        { kind: LimitKind.MAILBOXES, most: 15n, used: 2n, extra: 5n },
        { kind: LimitKind.DATABASES, used: 4n },
        { kind: LimitKind.DISK_SPEED, most: 50_000_000n },
        { kind: LimitKind.DIRECT_MAIL, most: 0n },
        { kind: LimitKind.SSH },
      ],
      reached: {
        visitorsRefused: 31n,
        programsEnded: 1n,
        slowed: { seconds: 240n },
        connectionsFull: { seconds: 5n },
      },
      month: {
        since: timestampFromDate(new Date("2026-12-01T00:00:00Z")),
        sitesBytes: 3n << 30n,
        programsBytes: 5n << 20n,
      },
    });
    expect(await screen.findByRole("heading", { name: "Plan: Small" })).toBeVisible();
    expect(screen.getByText("One site")).toBeVisible();
    expect(screen.getByText("Extras are in it: 5 more mailboxes.")).toBeVisible();
    expect(screen.getByRole("meter", { name: "CPU" })).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getByText("0.5 CPU of 1 CPU")).toBeVisible();
    expect(screen.getByText("1 of 1")).toBeVisible();
    expect(screen.getByText("50 MB/s")).toBeVisible();
    expect(screen.getByText("Not allowed")).toBeVisible();
    expect(screen.getByText("Container apps").nextSibling).toHaveTextContent(/^None$/);
    expect(screen.getByText("Scheduled jobs").nextSibling).toHaveTextContent(
      "None more than the 2 that it has",
    );
    // What has no limit is not among the limits.
    expect(screen.queryByText("Databases")).toBeNull();
    expect(screen.queryByText("SSH and the terminal")).toBeNull();
    const reached = screen.getByRole("region", { name: "Reached in the last seven days" });
    expect(within(reached).getAllByRole("listitem")).toHaveLength(3);
    expect(within(reached).getByText(/^31 visitors read that a site is busy/)).toBeVisible();
    expect(within(reached).getByText(/ask your host for a larger plan/)).toBeVisible();
    expect(screen.getByRole("region", { name: "Sent in December" })).toHaveTextContent(
      "3.0 GiB to the visitors of its sites, and 5.0 MiB by its own programs",
    );
    expect(screen.queryByRole("link", { name: "Change" })).toBeNull();
    await expectAccessible(container);
  });

  it("shows limits without a plan, and staff the way to change them", async () => {
    show({ limits: [{ kind: LimitKind.PROCESSES, most: 100n, used: 3n }] }, "owner");
    expect(await screen.findByRole("heading", { name: "Limits" })).toBeVisible();
    expect(await screen.findByText("None of them held the project back.")).toBeVisible();
    expect(await screen.findByRole("link", { name: "Change" })).toHaveAttribute(
      "href",
      "/console/accounts",
    );
    expect(screen.queryByText(/ask your host/)).toBeNull();
  });
});

describe("the project of a new customer", () => {
  it("says what is less, until when, and what it will be", async () => {
    show({
      planName: "Small",
      limits: [
        { kind: LimitKind.MAIL_RECIPIENTS, most: 100n, less: true, later: 500n },
        { kind: LimitKind.DIRECT_MAIL, most: 0n, less: true },
      ],
      newUntil: timestampFromDate(new Date("2027-01-25T10:00:00Z")),
    });
    const text = await screen.findByText(/^Until January 25, 2027, this project’s mailboxes/);
    expect(text).toHaveTextContent(/100 recipients an hour together/);
    expect(text).toHaveTextContent(/Afterwards: .*500.*Allowed\.$/);
  });

  it("does not save what is less as the project’s own", () => {
    expect(
      withoutExtras([
        { most: 100n, extra: 50n, less: true, later: 550n },
        { most: 0n, extra: 0n, less: true, later: undefined },
        { most: 7n, extra: 2n, less: false, later: undefined },
      ]).map((l) => l.most),
    ).toEqual([500n, undefined, 5n]);
  });
});

describe("what was reached", () => {
  it("is said for people", () => {
    expect(describeReached(undefined)).toEqual([]);
    expect(describeTime(59_000)).toBe("less than a minute");
    expect(describeTime(60_000)).toBe("1 minute");
    expect(describeTime(89 * 60_000)).toBe("89 minutes");
    expect(describeTime(5 * 3_600_000)).toBe("5 hours");
  });
});

describe("Promised", () => {
  const GiB = 1024 ** 3;
  const project = (id: string, nodeId: string, diskBytes: bigint, state = AccountState.READY) =>
    create(AccountSchema, {
      id,
      nodeId,
      state,
      limits: { cpuPercent: 200, memoryBytes: 2n << 30n, processes: 100, diskBytes },
    });
  const server = (features: string[]) =>
    createRouterTransport(({ service }) => {
      signedIn(service, { role: "owner", permissions: ["hosting.read"] });
      service(SetupService, {
        getInstallation: () => create(GetInstallationResponseSchema, { features }),
      });
      service(HostingService, {
        listAccounts: () =>
          create(ListAccountsResponseSchema, {
            accounts: [
              project("1", "n1", 50n << 30n),
              project("2", "n1", 0n),
              project("3", "n2", 0n),
              project("4", "n1", 0n, AccountState.REMOVING),
            ],
          }),
      });
      service(MonitorService, {
        getServerMetrics: () =>
          create(GetServerMetricsResponseSchema, {
            latest: {
              memoryTotal: 4n << 30n,
              disks: [{ path: "/", sizeBytes: 100n << 30n }],
            },
          }),
      });
    });

  it("adds up what a server's projects may have", async () => {
    const { container } = renderWithApi(<Promised nodeId="n1" cpus={2} />, server(["customers"]));
    expect(await screen.findByText("4 of 2, 2 times")).toBeVisible();
    expect(await screen.findByText("4.0 GiB of 3.0 GiB, 1.3 times")).toBeVisible();
    expect(screen.getByText("50.0 GiB of 100 GiB")).toBeVisible();
    expect(
      screen.getByText(
        "More than there is works as long as few use all they have. One has no limit for the disk.",
      ),
    ).toBeVisible();
    await expectAccessible(container);
  });

  it("keeps the same memory for the server as the agent", () => {
    expect(memoryForProjects(4 * GiB)).toBe(3 * GiB);
    expect(memoryForProjects(1 * GiB)).toBe(GiB / 2);
    expect(memoryForProjects(64 * GiB)).toBe(56 * GiB);
    expect(describePromise(1, 0)).toBe("");
    expect(describePromise(5, 5)).toBe("");
    expect(describePromise(5, 2)).toBe(", 2.5 times");
  });
});
