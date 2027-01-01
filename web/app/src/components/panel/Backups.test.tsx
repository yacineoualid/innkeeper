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
  LatelyService,
  type ListBackupsResponse,
  ListBackupsResponseSchema,
  OldVersions,
  SiteKind,
  SiteService,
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

/** All of them are behind a line, as most of the time nobody wants to know. */
const showAll = async () =>
  fireEvent.click(await screen.findByRole("button", { name: /^All backups, and how each went/ }));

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
    // Above it stands that the last one failed, and why; the list says so as well.
    expect(screen.getByText(/^The backup of .* failed$/)).toBeVisible();
    expect(screen.getAllByText(/The disk is full/)).toHaveLength(2);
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
              detail: "One backup that should be there is not, and we did not delete it.",
            },
          ],
        }),
      ),
    );
    expect(await screen.findByText(/^Earlier backups are gone\. One backup/)).toBeInTheDocument();
    await showAll();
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
    await showAll();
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
    expect(screen.getByText(/They take 5.0 MiB there/)).toBeInTheDocument();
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
    expect(await screen.findByText("There are no backups yet")).toBeInTheDocument();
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
      "/console/settings#backups",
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
    expect(await screen.findByText(/They are encrypted\.$/)).toBeInTheDocument();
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
    await showAll();
    const list = await screen.findByRole("list", { name: "Backups" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(10);
    fireEvent.click(screen.getByRole("button", { name: "Show all 12" }));
    expect(within(list).getAllByRole("listitem")).toHaveLength(12);
    fireEvent.click(screen.getByRole("button", { name: "Back up now" }));
    expect(await screen.findByText(/being backed up already/)).toBeInTheDocument();
  });

  it("begins with a day, says what happened since, and brings back what one wants", async () => {
    const night = (id: string, day: string) =>
      backup(id, BackupState.SUCCEEDED, {
        startedAt: at(`${day}T02:14:00Z`),
        createdAt: at(`${day}T02:14:00Z`),
        files: 41_200n,
        bytes: 4n << 30n,
      });
    const did = (id: string, when: string, brief: string) => ({
      id,
      at: at(when),
      name: "Tom",
      brief,
    });
    const { container } = renderWithApi(
      <Backups projectId="a1" canManage />,
      createRouterTransport(({ service }) => {
        signedIn(service, { customers: [{ name: "Annas" }] });
        service(BackupService, {
          listBackups: () => ({
            place: {},
            nightly: true,
            keep: { days: 7, weeks: 4, months: 1 },
            backups: [night("b2", "2026-12-22"), night("b1", "2026-12-20")],
          }),
          listBackupDatabases: () => ({ databases: [{ engine: "mariadb", name: "alice_shop" }] }),
          listBackupMailboxes: () => ({ mailboxes: [{ address: "anna@example.com" }] }),
          listBackupContainerApps: () => ({}),
        });
        service(SiteService, {
          listSites: () => ({
            sites: [
              { id: "s1", name: "shop", kind: SiteKind.PHP, createdAt: at("2026-01-01T00:00:00Z") },
              { id: "s2", name: "new", kind: SiteKind.PHP, createdAt: at("2026-12-21T00:00:00Z") },
            ],
          }),
        });
        // It answers in steps, as there can be much.
        service(LatelyService, {
          listLately: (req) =>
            req.before === ""
              ? {
                  happenings: [did("h3", "2026-12-23T10:00:00Z", "changed files of shop")],
                  next: "h3",
                }
              : {
                  happenings: [
                    did("h2", "2026-12-21T10:00:00Z", "made the site new"),
                    did("h1", "2026-12-01T10:00:00Z", "signed in"),
                  ],
                },
        });
      }),
    );
    const rows = async () =>
      within(await screen.findByRole("list", { name: "What is in it" }))
        .getAllByRole("listitem")
        .map((l) => l.textContent);
    await screen.findByText("alice_shop");
    expect(await rows()).toEqual([
      "shop Its files and its databaseBring it back…",
      "new Its files and its databaseBring it back…",
      "A file or a folder 41,200 filesLook inside",
      "Mail One mailbox. Only what is missing is addedWhich one…",
      "A database alone alice_shopWhich one…",
    ]);
    const since = async () =>
      within(await screen.findByRole("list", { name: "What happened since then" }))
        .getAllByRole("listitem")
        .map((l) => l.textContent?.replace(/^.*[AP]M /, ""));
    expect(await since()).toEqual(["Tom changed files of shop"]);
    expect(screen.getByRole("link", { name: "Which one…: mail" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/backups/b2/mail",
    );
    expect(screen.getByRole("list", { name: "How long they are kept" })).toHaveTextContent(
      "7 nights4 weeks1 month",
    );
    await expectAccessible(container);

    // Two days earlier, there was no other site, and more has happened since.
    fireEvent.click(screen.getByRole("radio", { name: /^Sunday, December 20/ }));
    expect(await screen.findByRole("heading", { name: "Sunday, December 20" })).toBeVisible();
    await screen.findByText("alice_shop");
    expect((await rows()).filter((t) => t?.includes("Bring it back"))).toHaveLength(1);
    await waitFor(async () =>
      expect(await since()).toEqual(["Tom changed files of shop", "Tom made the site new"]),
    );
  });
});
