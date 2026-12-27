// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type Backup,
  BackupKind,
  BackupPlaceSchema,
  BackupProblemKind,
  BackupSchema,
  BackupService,
  BackupState,
  type ListBackupsResponse,
  ListBackupsResponseSchema,
  OldVersions,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Backups } from "./Backups.tsx";

const at = (iso: string) => timestampFromDate(new Date(iso));

function backup(id: string, state: BackupState, more: Partial<Backup> = {}): Backup {
  return create(BackupSchema, {
    id,
    kind: BackupKind.NIGHTLY,
    state,
    createdAt: at("2026-12-22T02:00:00Z"),
    startedAt: at("2026-12-22T02:00:05Z"),
    place: "/var/backups/innkeeper",
    ...(more as object),
  });
}

function api(
  answer: ListBackupsResponse,
  calls: Record<string, (req: unknown) => void> = {},
  me?: Parameters<typeof signedIn>[1],
) {
  let now = answer;
  return createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(BackupService, {
      listBackups: () => now,
      startBackup: (req) => {
        calls.start?.(req);
        const b = backup("new", BackupState.WAITING, { kind: BackupKind.MANUAL });
        now = create(ListBackupsResponseSchema, { ...now, backups: [b, ...now.backups] });
        return { backup: b };
      },
      createBackupDownload: (req) => {
        calls.download?.(req);
        return { url: "/backups/download/x" };
      },
      setNightlyBackups: (req) => {
        calls.nightly?.(req);
        now = create(ListBackupsResponseSchema, { ...now, nightly: req.nightly });
        return {};
      },
    });
  });
}

const here = create(BackupPlaceSchema, { name: "/var/backups/innkeeper", sameDisk: true });

describe("Backups", () => {
  it("says that there has been no good backup for too long", async () => {
    renderWithApi(
      <Backups projectId="a1" canManage />,
      api(
        create(ListBackupsResponseSchema, {
          place: here,
          nightly: true,
          backups: [backup("b3", BackupState.FAILED, { problem: "The disk is full." })],
          problems: [
            { kind: BackupProblemKind.FAILED, detail: "The disk is full." },
            { kind: BackupProblemKind.MISSING, goodAt: at("2026-12-20T02:00:00Z") },
          ],
        }),
      ),
    );
    expect(await screen.findByText(/^There has been no good backup since/)).toBeInTheDocument();
    // The list below says that the last one failed, and why.
    expect(screen.getAllByText(/The disk is full/)).toHaveLength(1);
  });

  it("says that somebody deleted backups", async () => {
    const { container } = renderWithApi(
      <Backups projectId="a1" canManage />,
      api(
        create(ListBackupsResponseSchema, {
          place: here,
          nightly: true,
          backups: [
            backup("b2", BackupState.SUCCEEDED),
            backup("b1", BackupState.SUCCEEDED, { goneAt: at("2026-12-23T02:00:00Z") }),
          ],
          problems: [
            {
              kind: BackupProblemKind.GONE,
              detail: "One backup that should be there is not, and Innkeeper did not delete it.",
            },
          ],
        }),
      ),
    );
    expect(await screen.findByText(/^Earlier backups are gone\. One backup/)).toBeInTheDocument();
    const [last, gone] = within(screen.getByRole("list", { name: "Backups" })).getAllByRole(
      "listitem",
    );
    expect(last).toHaveTextContent("Done");
    expect(gone).toHaveTextContent(/Gone.*it was no longer in its place/);
    expect(screen.getAllByRole("button", { name: /^Look inside/ })).toHaveLength(1);
    await expectAccessible(container);
  });

  it("lists the backups, and says what they lack", async () => {
    const { container } = renderWithApi(
      <Backups projectId="a1" canManage />,
      api(
        create(ListBackupsResponseSchema, {
          place: here,
          nightly: true,
          nextAt: at("2026-12-23T02:00:00Z"),
          storedBytes: 5n << 20n,
          backups: [
            backup("b3", BackupState.FAILED, { problem: "The disk is full." }),
            backup("b2", BackupState.INCOMPLETE, {
              files: 12n,
              bytes: 2048n,
              addedBytes: 10n,
              problem: 'Could not read "x"',
            }),
            backup("b1", BackupState.SUCCEEDED, {
              files: 1204n,
              bytes: 64n << 20n,
              place: "backups at s3.example.com",
              whileRunning: true,
            }),
          ],
        }),
      ),
    );
    const list = await screen.findByRole("list", { name: "Backups" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent("Failed");
    expect(items[0]).toHaveTextContent("The disk is full.");
    expect(items[1]).toHaveTextContent("Incomplete");
    expect(items[1]).toHaveTextContent("12 files, 2.0 KiB; 10 B added");
    expect(items[2]).toHaveTextContent("1,204 files, 64.0 MiB");
    expect(items[2]).toHaveTextContent("In an earlier place, backups at s3.example.com");
    expect(items[1]).not.toHaveTextContent("earlier place");
    expect(screen.getByText(/Its backups take 5.0 MiB there/)).toBeInTheDocument();
    expect(screen.getByText(/the project stands still/)).toBeInTheDocument();
    expect(items[2]).toHaveTextContent("Taken while the project was running.");
    expect(items[1]).not.toHaveTextContent("while the project was running");
    expect(screen.getByText(/on the same disk as the projects/)).toBeInTheDocument();
    expect(screen.getByText(/The next one is due/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("backs up now, and turns the nightly ones off", async () => {
    const start = vi.fn();
    const nightly = vi.fn();
    renderWithApi(
      <Backups projectId="a1" canManage />,
      api(
        create(ListBackupsResponseSchema, {
          place: create(BackupPlaceSchema, { name: "b at s3", oldVersions: OldVersions.KEPT }),
          nightly: true,
        }),
        { start, nightly },
      ),
    );
    expect(await screen.findByText("There are no backups yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back up now" }));
    expect(await screen.findByText("Waiting")).toBeInTheDocument();
    expect(start.mock.calls[0]?.[0]).toMatchObject({ accountId: "a1" });
    expect(screen.getByText("By hand")).toBeInTheDocument();
    // One at a time.
    await waitFor(() => expect(screen.getByRole("button", { name: "Back up now" })).toBeDisabled());
    const toggle = screen.getByRole("switch", { name: "Back up every night" });
    await waitFor(() => expect(toggle).toBeEnabled());
    fireEvent.click(toggle);
    expect(
      await screen.findByText("Nightly backups are off for this project."),
    ).toBeInTheDocument();
    expect(nightly.mock.calls[0]?.[0]).toMatchObject({ accountId: "a1", nightly: false });
  });

  it("leads to Settings when there is no place, and shows damage", async () => {
    const { unmount } = renderWithApi(
      <Backups projectId="a1" canManage />,
      api(create(ListBackupsResponseSchema, { nightly: true })),
    );
    expect(await screen.findByText(/This project is not backed up/)).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Settings" })).toHaveAttribute(
      "href",
      "/console/settings",
    );
    expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
    unmount();
    renderWithApi(
      <Backups projectId="a1" canManage={false} />,
      api(create(ListBackupsResponseSchema, { place: here, nightly: true, damage: "It broke." })),
    );
    expect(await screen.findByText(/may be damaged. It broke./)).toBeInTheDocument();
    // Readers only see.
    expect(screen.queryByRole("switch")).toBeNull();
    expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
  });

  it("gives all of the project as one file, from the newest backup that is there", async () => {
    const asked: unknown[] = [];
    const clicked = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    renderWithApi(
      <Backups projectId="a1" canManage />,
      api(
        create(ListBackupsResponseSchema, {
          place: here,
          nightly: true,
          backups: [
            backup("b4", BackupState.FAILED),
            backup("b3", BackupState.SUCCEEDED, { goneAt: at("2026-12-22T03:00:00Z") }),
            backup("b2", BackupState.INCOMPLETE, { problem: "One database could not be read." }),
          ],
        }),
        { download: (req) => asked.push(req) },
      ),
    );
    const button = await screen.findByRole("button", { name: "Download everything" });
    await waitFor(() => expect(button).toBeEnabled());
    expect(screen.getByText(/It is missing in the file, too/)).toBeVisible();
    await expectAccessible();
    fireEvent.click(button);
    await waitFor(() => expect(asked).toHaveLength(1));
    expect(asked[0]).toMatchObject({ backupId: "b2", part: { case: "all", value: true } });
    await waitFor(() => expect(clicked).toHaveBeenCalledOnce());
    clicked.mockRestore();
  });

  it("offers no file with everything before there is a backup", async () => {
    renderWithApi(
      <Backups projectId="a1" canManage />,
      api(create(ListBackupsResponseSchema, { place: here, nightly: true })),
    );
    expect(await screen.findByRole("button", { name: "Download everything" })).toBeDisabled();
    expect(screen.getByText(/there is none yet\. Choose Back up now above first/)).toBeVisible();
  });

  it("tells a customer what matters to them, and nothing of the host's bucket", async () => {
    const customer = { customers: [{ name: "Annas" }] };
    const { unmount } = renderWithApi(
      <Backups projectId="a1" canManage />,
      api(create(ListBackupsResponseSchema, {}), {}, customer),
    );
    expect(await screen.findByText(/Your host chooses one/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Settings" })).toBeNull();
    unmount();
    // The control plane keeps the place's name from them.
    const place = { sameDisk: true, oldVersions: OldVersions.NOT_KEPT };
    renderWithApi(
      <Backups projectId="a1" canManage />,
      api(create(ListBackupsResponseSchema, { place }), {}, customer),
    );
    expect(await screen.findByText(/are backed up, encrypted\.$/)).toBeInTheDocument();
    expect(screen.getByText(/on the same disk as the projects/)).toBeInTheDocument();
    expect(screen.queryByText(/versioning/)).toBeNull();
  });

  it("shows ten at first, and why a call failed", async () => {
    const many = Array.from({ length: 12 }, (_, i) =>
      backup(`b${i}`, BackupState.SUCCEEDED, { files: 1n }),
    );
    renderWithApi(
      <Backups projectId="a1" canManage />,
      createRouterTransport(({ service }) => {
        service(BackupService, {
          listBackups: () =>
            create(ListBackupsResponseSchema, { place: here, nightly: true, backups: many }),
          startBackup: () => {
            throw new ConnectError(
              "the project is being backed up already",
              Code.FailedPrecondition,
            );
          },
        });
      }),
    );
    const list = await screen.findByRole("list", { name: "Backups" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(10);
    fireEvent.click(screen.getByRole("button", { name: "Show all 12" }));
    expect(within(list).getAllByRole("listitem")).toHaveLength(12);
    fireEvent.click(screen.getByRole("button", { name: "Back up now" }));
    expect(await screen.findByText(/being backed up already/)).toBeInTheDocument();
  });
});
