// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  HostingService,
  LimitsSchema,
  ListAccountsResponseSchema,
  ListSitesResponseSchema,
  ServerSchema,
  SiteService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { NewProject } from "./NewProject.tsx";
import { ProjectList } from "./ProjectList.tsx";
import { ProjectPage } from "./ProjectPage.tsx";

const shop = create(AccountSchema, {
  id: "a1",
  name: "shop",
  uid: 100001,
  home: "/home/shop",
  nodeName: "main",
  state: AccountState.READY,
  limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1024n ** 3n, processes: 200 }),
  createdAt: timestampFromDate(new Date("2026-12-18T12:00:00Z")),
});

function api(
  accounts = [shop],
  servers = [create(ServerSchema, { id: "n1", name: "main", online: true })],
  onCreate = vi.fn(),
) {
  return createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () => create(ListAccountsResponseSchema, { accounts, servers }),
      createAccount: (req: CreateAccountRequest) => {
        onCreate(req);
        return create(CreateAccountResponseSchema, {
          account: create(AccountSchema, { id: "a2", name: req.name }),
        });
      },
    });
    service(SiteService, { listSites: () => create(ListSitesResponseSchema, { sites: [] }) });
  });
}

describe("ProjectList", () => {
  it("lists the projects with their state and server", async () => {
    renderWithApi(<ProjectList />, api());
    const list = await screen.findByRole("list", { name: "Projects" });
    const item = within(list).getByRole("listitem");
    expect(within(item).getByRole("link", { name: "shop" })).toHaveAttribute(
      "href",
      "/panel/projects/a1",
    );
    expect(within(item).getByText("Ready")).toBeInTheDocument();
    expect(within(item).getByText(/^main · /)).toBeInTheDocument();
    await expectAccessible();
  });

  it("says when there are none", async () => {
    renderWithApi(<ProjectList />, api([]));
    expect(await screen.findByText("No projects yet")).toBeInTheDocument();
  });
});

describe("NewProject", () => {
  it("checks the name, then creates the project with the default limits", async () => {
    const onCreate = vi.fn();
    renderWithApi(<NewProject />, api([shop], undefined, onCreate));
    const name = await screen.findByLabelText("Name");
    fireEvent.change(name, { target: { value: "Bad Name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(
      await screen.findByText("Use 3 to 16 lowercase letters and digits, starting with a letter."),
    ).toBeInTheDocument();
    expect(onCreate).not.toHaveBeenCalled();
    await expectAccessible();

    fireEvent.change(name, { target: { value: "blog" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalled());
    const req = onCreate.mock.calls[0]?.[0] as CreateAccountRequest;
    expect(req.name).toBe("blog");
    expect(req.limits).toBeUndefined();
    expect(req.nodeId).toBe("");
  });

  it("says when there is no web server", async () => {
    renderWithApi(<NewProject />, api([], []));
    expect(await screen.findByText(/has none yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create project" })).not.toBeInTheDocument();
  });
});

describe("ProjectPage", () => {
  it("shows the project's empty sites and its resources", async () => {
    renderWithApi(<ProjectPage id="a1" />, api());
    expect(await screen.findByRole("heading", { name: "shop" })).toBeInTheDocument();
    expect(await screen.findByText("No sites yet")).toBeInTheDocument();
    expect(screen.getByText("shop (UID 100001)")).toBeInTheDocument();
    expect(screen.getByText("/home/shop")).toBeInTheDocument();
    expect(screen.getByText("1.0 GiB")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All projects" })).toHaveAttribute("href", "/panel");
    await expectAccessible();
  });

  it("says when the project is gone", async () => {
    renderWithApi(<ProjectPage id="nope" />, api());
    expect(await screen.findByText(/does not exist, or it was removed/)).toBeInTheDocument();
  });
});
