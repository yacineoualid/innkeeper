// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BackupKind,
  BackupService,
  BackupState,
  type GetOwnBackupResponse,
  GetOwnBackupResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OwnBackup } from "./OwnBackup.tsx";

const at = timestampFromDate(new Date("2026-12-23T04:30:00Z"));
const place = { name: "/srv/backups" };
const done = {
  id: "b1",
  kind: BackupKind.NIGHTLY,
  state: BackupState.SUCCEEDED,
  createdAt: at,
  endedAt: at,
};

function show(own: GetOwnBackupResponse, who: { canManage: boolean; canTakeKit: boolean }) {
  let now = own;
  let kits = 0;
  return renderWithApi(
    <StepUpProvider>
      <OwnBackup {...who} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(BackupService, {
        getOwnBackup: () => now,
        startOwnBackup: () => {
          const backup = { id: "b2", state: BackupState.WAITING, createdAt: at };
          now = create(GetOwnBackupResponseSchema, { place, backups: [backup, done] });
          return { backup };
        },
        getRecoveryKit: () => {
          kits++;
          if (kits === 1)
            throw new ConnectError("the bucket's secret key is missing", Code.FailedPrecondition);
          now = create(GetOwnBackupResponseSchema, {
            place,
            backups: [done],
            kitTakenAt: at,
            kitTakenBy: "Olive Owner",
          });
          return { fileName: "innkeeper-recovery-kit-web1-2026-12-23.txt", content: "THE KIT" };
        },
      });
    }),
  );
}

afterEach(() => vi.restoreAllMocks());

describe("OwnBackup", () => {
  it("says that nothing is backed up without a place", async () => {
    show(create(GetOwnBackupResponseSchema, {}), { canManage: true, canTakeKit: true });
    expect(await screen.findByText(/^Innkeeper is not backed up yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("gives an owner the recovery kit", async () => {
    const files: Blob[] = [];
    const names: string[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => {
      files.push(b);
      return "blob:kit";
    });
    URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      names.push(this.download);
    });
    const { container } = show(
      create(GetOwnBackupResponseSchema, {
        place,
        backups: [done],
        nextAt: at,
        storedBytes: 4096n,
      }),
      { canManage: true, canTakeKit: true },
    );
    expect(await screen.findByText(/^Nobody has the recovery kit yet/)).toBeInTheDocument();
    expect(screen.getByText("Done")).toBeInTheDocument();
    expect(screen.getByText(/They take 4.0 KiB there/)).toBeInTheDocument();
    await expectAccessible(container);
    const button = screen.getByRole("button", { name: "Download the recovery kit" });
    fireEvent.click(button);
    expect(await screen.findByText(/bucket's secret key is missing/i)).toBeInTheDocument();
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);
    expect(await screen.findByText(/^Keep it away from this server/)).toBeInTheDocument();
    expect(names).toEqual(["innkeeper-recovery-kit-web1-2026-12-23.txt"]);
    expect(files[0]?.size).toBe("THE KIT".length);
    expect(await screen.findByText(/^Olive Owner last took it/)).toBeInTheDocument();
    expect(screen.queryByText(/^Nobody has the recovery kit/)).toBeNull();
    // The page does not show the key.
    expect(container).not.toHaveTextContent("THE KIT");
  });

  it("backs up now, and says that a kit is outdated", async () => {
    show(
      create(GetOwnBackupResponseSchema, {
        place,
        backups: [{ ...done, state: BackupState.FAILED, problem: "The disk is full." }],
        kitTakenAt: at,
        kitOutdated: true,
      }),
      { canManage: true, canTakeKit: false },
    );
    expect(await screen.findByText(/^Backups go to another place now/)).toBeInTheDocument();
    expect(screen.getByText("The disk is full.")).toBeInTheDocument();
    expect(screen.getByText("Only an owner can download it.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Download the recovery kit" })).toBeNull();
    const button = screen.getByRole("button", { name: "Back Innkeeper up now" });
    fireEvent.click(button);
    expect(await screen.findByText("Waiting")).toBeInTheDocument();
    expect(button).toBeDisabled();
  });
});
