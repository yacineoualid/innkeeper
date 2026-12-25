// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  BackupService,
  DeleteRemovedProjectResponseSchema,
  HostingService,
  ListAccountsResponseSchema,
  ListRemovedProjectsResponseSchema,
  type RemovedProject,
  RemovedProjectSchema,
  RestoreProjectResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { AccountList } from "./AccountList.tsx";
import { RemovedProjects } from "./RemovedProjects.tsx";

const day = (d: number) => timestampFromDate(new Date(Date.now() + d * 24 * 3600_000));

const shop = create(RemovedProjectSchema, {
  accountId: "a1",
  name: "shop",
  server: "web-1",
  removedAt: day(-1),
  keptUntil: day(29),
  backupAt: day(-1),
  place: "/var/backups/innkeeper",
});

function renderList(projects: RemovedProject[], canManage = true) {
  const restore = vi.fn();
  const remove = vi.fn();
  renderWithApi(
    <StepUpProvider>
      <RemovedProjects canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(BackupService, {
        listRemovedProjects: () => create(ListRemovedProjectsResponseSchema, { projects }),
        restoreProject: (req) => {
          restore(req.accountId);
          if (req.accountId === "a2")
            throw new ConnectError("its server is off", Code.FailedPrecondition);
          return create(RestoreProjectResponseSchema, {});
        },
        deleteRemovedProject: (req) => {
          remove(req.accountId);
          return create(DeleteRemovedProjectResponseSchema, {});
        },
      });
    }),
  );
  return { restore, remove };
}

describe("RemovedProjects", () => {
  it("puts a project back, or deletes its backups after a warning", async () => {
    const { restore, remove } = renderList([shop]);
    const li = within(await screen.findByRole("list", { name: "Removed projects" }));
    expect(li.getByText(/^Removed from web-1 .* · Its backups are deleted /)).toBeInTheDocument();
    expect(li.getByText(/^Its newest backup is of /)).toHaveTextContent("/var/backups/innkeeper");
    fireEvent.click(li.getByRole("button", { name: "Put shop back" }));
    await waitFor(() => expect(restore).toHaveBeenCalledWith("a1"));

    await waitFor(() =>
      expect(li.getByRole("button", { name: "Delete the backups of shop" })).toBeEnabled(),
    );
    fireEvent.click(li.getByRole("button", { name: "Delete the backups of shop" }));
    expect(li.getByText(/Nothing of it can be brought back/)).toBeInTheDocument();
    fireEvent.click(li.getByRole("button", { name: "Keep them" }));
    expect(remove).not.toHaveBeenCalled();
    fireEvent.click(li.getByRole("button", { name: "Delete the backups of shop" }));
    fireEvent.click(li.getByRole("button", { name: "Delete the backups of shop" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith("a1"));
  });

  it("says what is in the way", async () => {
    renderList([
      create(RemovedProjectSchema, {
        ...shop,
        obstacle: "Another project is named shop now.",
        backupProblem: "A table.",
        problem: "The access key may not do that in this bucket.",
      }),
      create(RemovedProjectSchema, { ...shop, accountId: "a2", name: "blog" }),
    ]);
    const put = await screen.findByRole("button", { name: "Put shop back" });
    expect(put).toBeDisabled();
    expect(screen.getByText(/Another project is named shop now/)).toBeInTheDocument();
    expect(screen.getByText(/lacks something\. A table\./)).toBeInTheDocument();
    expect(screen.getByText(/could not be deleted yet.*access key/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Put blog back" }));
    expect(await screen.findByText("Its server is off.")).toBeInTheDocument();
  });

  it("offers nothing for one whose backups are being deleted", async () => {
    renderList([
      create(RemovedProjectSchema, {
        ...shop,
        keptUntil: day(-0.1),
        obstacle: "Its backups are being deleted.",
      }),
    ]);
    expect(await screen.findByText("Its backups are being deleted.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByText(/Its newest backup is of/)).not.toBeInTheDocument();
  });

  it("only shows them to those who may not change anything", async () => {
    renderList([shop], false);
    await screen.findByRole("list", { name: "Removed projects" });
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows nothing if there are none", async () => {
    renderList([]);
    await new Promise((done) => setTimeout(done, 50));
    expect(document.body).not.toHaveTextContent("Removed projects");
  });

  it("shows a project as soon as it leaves the list of accounts", async () => {
    let there = true;
    renderWithApi(
      <StepUpProvider>
        <AccountList canManage={false} />
        <RemovedProjects canManage />
      </StepUpProvider>,
      createRouterTransport(({ service }) => {
        service(HostingService, {
          listAccounts: () =>
            create(ListAccountsResponseSchema, {
              accounts: there ? [create(AccountSchema, { id: "a1", name: "shop" })] : [],
            }),
        });
        service(BackupService, {
          listRemovedProjects: () =>
            create(ListRemovedProjectsResponseSchema, { projects: there ? [] : [shop] }),
        });
      }),
    );
    await screen.findByRole("list", { name: "Hosting accounts" });
    expect(screen.queryByRole("list", { name: "Removed projects" })).not.toBeInTheDocument();
    there = false;
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByRole("list", { name: "Removed projects" })).toHaveTextContent("shop");
    expect(screen.queryByRole("list", { name: "Hosting accounts" })).not.toBeInTheDocument();
  });
});
