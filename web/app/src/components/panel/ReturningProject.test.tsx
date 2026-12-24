// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  BackupService,
  ListBackupsResponseSchema,
  ReleaseProjectResponseSchema,
  type Restore,
  RestoreProjectResponseSchema,
  RestoreSchema,
  RestoreState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { ReturningProject } from "./ReturningProject.tsx";

function renderIt(restores: Restore[], canManage = true) {
  const again = vi.fn();
  const release = vi.fn();
  renderWithApi(
    <ReturningProject projectId="p1" canManage={canManage} />,
    createRouterTransport(({ service }) => {
      service(BackupService, {
        listBackups: () => create(ListBackupsResponseSchema, { restores }),
        restoreProject: (req) => {
          again(req.accountId);
          return create(RestoreProjectResponseSchema, {});
        },
        releaseProject: (req) => {
          release(req.accountId);
          return create(ReleaseProjectResponseSchema, {});
        },
      });
    }),
  );
  return { again, release };
}

const running = create(RestoreSchema, {
  id: "r1",
  whole: true,
  inPlace: true,
  state: RestoreState.RUNNING,
  backupAt: timestampFromDate(new Date("2026-12-01T12:00:00Z")),
});
const failed = create(RestoreSchema, {
  ...running,
  state: RestoreState.FAILED,
  problem: "The database shop_blog could not be loaded: x.",
});

describe("ReturningProject", () => {
  it("says that there is nothing to put back", async () => {
    const { release } = renderIt([]);
    expect(
      await screen.findByText("Its server was lost, and there is no backup of the project."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Let it run as it is" }));
    await waitFor(() => expect(release).toHaveBeenCalledWith("p1"));
  });

  it("says that the project is on its way", async () => {
    renderIt([running]);
    expect(await screen.findByText(/is being put back from its backup of/)).toHaveTextContent(
      "its sites are closed to visitors and nothing of it runs",
    );
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("has somebody choose when its data does not come", async () => {
    const { again, release } = renderIt([failed]);
    expect(await screen.findByText(/shop_blog could not be loaded/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(again).toHaveBeenCalledWith("p1"));
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Let it run as it is" })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Let it run as it is" }));
    await waitFor(() => expect(release).toHaveBeenCalledWith("p1"));
  });

  it("offers nothing to those who may not change it", async () => {
    renderIt([failed], false);
    expect(await screen.findByText(/shop_blog could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
