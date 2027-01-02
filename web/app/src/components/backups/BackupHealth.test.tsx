// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  BackupProblemKind,
  BackupService,
  GetCurrentUserResponseSchema,
  GetOwnBackupResponseSchema,
  type ListBackupProblemsResponse,
  ListBackupProblemsResponseSchema,
  type Setup,
  SetupSchema,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BackupHealth } from "./BackupHealth.tsx";

const kit = create(GetOwnBackupResponseSchema, {
  place: { name: "/srv/backups" },
  kitTakenAt: timestampFromDate(new Date("2026-12-01T10:00:00Z")),
});

function api(list: ListBackupProblemsResponse, setup?: Setup, asked = vi.fn(), own = kit) {
  return createRouterTransport(({ service }) => {
    service(BackupService, { listBackupProblems: () => list, getOwnBackup: () => own });
    service(SetupService, {
      getSetup: () => {
        asked();
        return { setup };
      },
    });
  });
}

const at = timestampFromDate(new Date("2026-12-22T02:00:00Z"));
const owner = create(GetCurrentUserResponseSchema, {
  permissions: ["hosting.read", "settings.read"],
});
const withRelay = create(SetupSchema, { answers: { email: { host: "smtp.example.com" } } });

describe("BackupHealth", () => {
  it("says that all is well", async () => {
    renderWithApi(
      <BackupHealth me={owner} />,
      api(create(ListBackupProblemsResponseSchema, { hasPlace: true, projects: 3 }), withRelay),
    );
    expect(
      await screen.findByText("3 projects are backed up every night, and nothing is wrong."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Nobody is written to/)).toBeNull();
  });

  it("says that nothing is backed up without a place", async () => {
    renderWithApi(
      <BackupHealth me={owner} />,
      api(create(ListBackupProblemsResponseSchema, {}), withRelay),
    );
    expect(await screen.findByText(/^Nothing is backed up/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute(
      "href",
      "/console/settings#backups",
    );
  });

  it("lists what is wrong, and links to the projects", async () => {
    const problem = (project: string, kind: BackupProblemKind, detail = "") => ({
      accountId: `id-${project}`,
      project,
      kind,
      detail,
      at,
    });
    const { container } = renderWithApi(
      <BackupHealth me={owner} />,
      api(
        create(ListBackupProblemsResponseSchema, {
          hasPlace: true,
          projects: 9,
          problems: [
            problem("alice", BackupProblemKind.FAILED, "The disk is full."),
            problem("bob", BackupProblemKind.INCOMPLETE, "x is missing."),
            problem("carol", BackupProblemKind.DAMAGED, "A pack is gone."),
            { ...problem("dan", BackupProblemKind.MISSING), goodAt: at },
            problem("erin", BackupProblemKind.MISSING),
            problem("fay", BackupProblemKind.MISSING, "Its server, web2, is not connected."),
          ],
        }),
        create(SetupSchema, {
          answers: { email: { host: "smtp.example.com" } },
          emailStatus: { problem: "Nothing listens at smtp.example.com:587." },
        }),
      ),
    );
    const list = await screen.findByRole("list", { name: "Problems with backups" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "Show all 6" }));
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(6);
    expect(items[0]).toHaveTextContent(/^aliceFailedThe backup of .+ failed\. The disk is full\.$/);
    expect(items[1]).toHaveTextContent(/is incomplete\. x is missing\.$/);
    expect(items[2]).toHaveTextContent(/may be damaged\. A pack is gone\. A new backup/);
    expect(items[3]).toHaveTextContent(/no good backup since .*2026/);
    expect(items[4]).toHaveTextContent(/no good backup yet\.$/);
    expect(items[5]).toHaveTextContent(
      /no good backup yet\. Its server, web2, is not connected\.$/,
    );
    expect(screen.getByRole("link", { name: "alice" })).toHaveAttribute(
      "href",
      "/panel/projects/id-alice/backups",
    );
    expect(await screen.findByText(/could not be sent\. Nothing listens/)).toBeInTheDocument();
    expect(screen.queryByText(/nothing is wrong/)).toBeNull();
    await expectAccessible(container);
  });

  it("reminds of the recovery kit, and names Innkeeper itself", async () => {
    renderWithApi(
      <BackupHealth me={owner} />,
      api(
        create(ListBackupProblemsResponseSchema, {
          hasPlace: true,
          problems: [{ project: "Innkeeper itself", kind: BackupProblemKind.MISSING }],
        }),
        withRelay,
        vi.fn(),
        create(GetOwnBackupResponseSchema, { place: { name: "/srv/backups" } }),
      ),
    );
    expect(await screen.findByRole("link", { name: "Innkeeper itself" })).toHaveAttribute(
      "href",
      "/console/settings#backups",
    );
    expect(await screen.findByText(/^Nobody has the recovery kit yet/)).toBeInTheDocument();
  });

  it("says that nobody is written to, to those who may see the settings", async () => {
    const list = create(ListBackupProblemsResponseSchema, { hasPlace: true, projects: 1 });
    const { unmount } = renderWithApi(
      <BackupHealth me={owner} />,
      api(list, create(SetupSchema, {})),
    );
    expect(
      await screen.findByText(/^Nobody is written to when a backup fails/),
    ).toBeInTheDocument();
    unmount();
    const asked = vi.fn();
    const support = create(GetCurrentUserResponseSchema, { permissions: ["hosting.read"] });
    renderWithApi(<BackupHealth me={support} />, api(list, create(SetupSchema, {}), asked));
    expect(await screen.findByText(/^One project is backed up/)).toBeInTheDocument();
    expect(asked).not.toHaveBeenCalled();
  });
});
