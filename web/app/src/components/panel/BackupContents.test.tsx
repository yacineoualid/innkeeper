// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BackupFileType,
  BackupPlaceSchema,
  BackupSchema,
  BackupService,
  BackupState,
  ListBackupsResponseSchema,
  type Restore,
  RestoreItemSchema,
  RestoreSchema,
  RestoreState,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Backups } from "./Backups.tsx";

const at = (iso: string) => timestampFromDate(new Date(iso));

const folders: Record<string, { name: string; type: BackupFileType; size?: bigint }[]> = {
  "": [
    { name: "sites", type: BackupFileType.FOLDER },
    { name: "current", type: BackupFileType.LINK },
    { name: "notes.txt", type: BackupFileType.FILE, size: 2048n },
  ],
  sites: [
    { name: "blog", type: BackupFileType.FOLDER },
    { name: "press", type: BackupFileType.FOLDER },
  ],
};

/** Into which backup somebody looks stands in the address, as on the page of a project. */
function Page({ canManage }: { canManage: boolean }) {
  const [item, part] = useLocation({ select: (l) => l.pathname })
    .split("/")
    .slice(5);
  return <Backups projectId="a1" canManage={canManage} canTake item={item} part={part} />;
}

function open(
  restore: (req: unknown) => void = () => {},
  restores: Restore[] = [],
  download: (req: unknown) => void = () => {},
  canManage = true,
  into = "",
) {
  const now = restores;
  return renderWithApi(
    <Page canManage={canManage} />,
    createRouterTransport(({ service }) => {
      service(BackupService, {
        listBackups: () =>
          create(ListBackupsResponseSchema, {
            place: create(BackupPlaceSchema, { name: "/srv/backups" }),
            nightly: true,
            restores: now,
            backups: [
              create(BackupSchema, {
                id: "b2",
                state: BackupState.FAILED,
                createdAt: at("2026-12-23T02:00:00Z"),
              }),
              create(BackupSchema, {
                id: "b1",
                state: BackupState.SUCCEEDED,
                createdAt: at("2026-12-22T02:00:00Z"),
              }),
            ],
          }),
        listBackupFiles: (req) => {
          const files = folders[req.path];
          if (!files) throw new ConnectError("the backup has no such folder", Code.NotFound);
          return { files };
        },
        listBackupDatabases: () => ({
          databases: [
            { engine: "mariadb", name: "alice_shop", bytes: 1024n, exists: true },
            { engine: "postgresql", name: "alice_gone", bytes: 10n, exists: false },
          ],
        }),
        listBackupContainerApps: () => ({
          apps: [
            { name: "old", volumes: [{ name: "data", bytes: 10n }], exists: false },
            {
              name: "shop",
              volumes: [
                { name: "data", bytes: 4096n },
                { name: "uploads", bytes: 10n },
              ],
              exists: true,
            },
          ],
        }),
        listBackupMailboxes: () => ({
          mailboxes: [
            {
              address: "anna@example.com",
              messages: 1204n,
              bytes: 5n << 20n,
              exists: true,
              folders: [
                { name: "INBOX", messages: 1203n, bytes: 4n << 20n },
                { name: "Old/2025", messages: 1n, bytes: 1n << 20n },
              ],
            },
            {
              address: "gone@example.com",
              messages: 0n,
              exists: false,
              folders: [{ name: "INBOX" }],
            },
          ],
        }),
        createBackupDownload: (req) => {
          download(req.part);
          return { url: "/backups/download/t1" };
        },
        restoreBackup: (req) => {
          restore(req);
          const r = create(RestoreSchema, {
            id: "r1",
            state: RestoreState.BACKING_UP,
            inPlace: req.inPlace,
            items: req.items,
            createdAt: at("2026-12-23T10:00:00Z"),
            backupAt: at("2026-12-22T02:00:00Z"),
          });
          now.unshift(r);
          return { restore: r };
        },
      });
    }),
    `/panel/projects/a1/backups/${into}`,
  );
}

/** All that is in the only good one, from the page of its day. */
const lookInside = async () => {
  fireEvent.click(await screen.findByRole("link", { name: /^Several things at once/ }));
  await screen.findByRole("list", { name: "Files in the home" });
  await screen.findByRole("checkbox", { name: "alice_shop" });
};

describe("BackupContents", () => {
  it("puts folders of a mailbox back, without a choice of where to", async () => {
    const restore = vi.fn();
    const { container } = open(restore);
    await lookInside();
    const box = await screen.findByRole("checkbox", { name: /^anna@example.com/ });
    expect(screen.getByText("1,204 messages, 5.0 MiB")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: /^gone@example.com/ })).toBeDisabled();
    expect(screen.getByText(/add this mailbox under Email first/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Folders of gone@example.com" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Folders of anna@example.com" }));
    const folders = screen.getByRole("list", { name: "Folders of anna@example.com" });
    fireEvent.click(within(folders).getByRole("checkbox", { name: /^Old\/2025/ }));
    const chosen = () =>
      within(screen.getByRole("list", { name: "Chosen" }))
        .getAllByRole("listitem")
        .map((i) => i.textContent);
    expect(chosen()).toEqual(["Old/2025 of anna@example.com"]);
    expect(screen.queryByRole("radio", { name: /In place of what is there/ })).toBeNull();
    // All of it stands for its folders.
    fireEvent.click(box);
    expect(chosen()).toEqual(["the mail of anna@example.com"]);
    expect(within(folders).getByRole("checkbox", { name: /^INBOX/ })).toBeDisabled();
    await expectAccessible(container);
    fireEvent.click(box);
    fireEvent.click(within(folders).getByRole("checkbox", { name: /^INBOX/ }));
    fireEvent.click(screen.getByRole("button", { name: "Put back" }));
    await waitFor(() => expect(restore).toHaveBeenCalledOnce());
    expect(restore.mock.calls[0]?.[0]).toMatchObject({
      inPlace: false,
      items: [
        { item: { case: "mailbox", value: { address: "anna@example.com", folder: "INBOX" } } },
      ],
    });
    expect(await screen.findByText("INBOX of anna@example.com")).toBeInTheDocument();
    expect(screen.getByText(/into the mailbox/)).toBeInTheDocument();
  });

  it("puts a site and its database back in place, once that is confirmed", async () => {
    const restore = vi.fn();
    const { container } = open(restore);
    await lookInside();
    await expectAccessible(container);
    expect(screen.getByRole("button", { name: "Put back" })).toBeDisabled();
    // A link comes with its folder only.
    expect(screen.queryByRole("checkbox", { name: "Choose current" })).toBeNull();
    expect(screen.getByText(/it comes back with its folder/)).toBeInTheDocument();
    expect(screen.getByText(/the project no longer has it/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: "alice_shop" }));
    fireEvent.click(screen.getByRole("button", { name: "sites, folder" }));
    const list = await screen.findByRole("list", { name: "Files in sites" });
    fireEvent.click(within(list).getByRole("checkbox", { name: "Choose press" }));
    const chosen = screen.getByRole("list", { name: "Chosen" });
    expect(
      within(chosen)
        .getAllByRole("listitem")
        .map((i) => i.textContent),
    ).toEqual(["the database alice_shop", "sites/press"]);

    fireEvent.click(screen.getByRole("radio", { name: "In place of what is there" }));
    fireEvent.click(screen.getByRole("button", { name: "Put back" }));
    const dialog = await screen.findByRole("dialog", { name: /in place of what is there/ });
    expect(within(dialog).getByText("sites/press")).toBeInTheDocument();
    expect(restore).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Back up and put back" }));

    // Back in the list, it shows how that does.
    const put = await screen.findByRole("region", { name: "Put back" });
    expect(await within(put).findByText("Backing up first")).toBeInTheDocument();
    expect(put).toHaveTextContent("in place");
    expect(restore.mock.calls[0]?.[0]).toMatchObject({
      backupId: "b1",
      inPlace: true,
      items: [
        { item: { case: "database", value: { engine: "mariadb", name: "alice_shop" } } },
        { item: { case: "file", value: "sites/press" } },
      ],
    });
  });

  it("shows only that part for which somebody came", async () => {
    open(undefined, [], undefined, true, "b1/mail");
    expect(await screen.findByRole("heading", { level: 1, name: "Mail" })).toBeVisible();
    expect(await screen.findByRole("checkbox", { name: /^anna@example.com/ })).toBeVisible();
    expect(screen.queryByRole("checkbox", { name: "alice_shop" })).toBeNull();
    expect(screen.queryByRole("list", { name: "Files in the home" })).toBeNull();
    // Mail goes nowhere but into its mailbox.
    expect(screen.queryByRole("radio")).toBeNull();
    await expectAccessible();
  });

  it("does not take a folder and what is in it", async () => {
    const restore = vi.fn();
    open(restore);
    await lookInside();
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose sites" }));
    expect(screen.getByRole("checkbox", { name: "Choose all of the home" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "sites, folder" }));
    const list = await screen.findByRole("list", { name: "Files in sites" });
    const press = within(list).getByRole("checkbox", { name: "Choose press" });
    expect(press).toBeChecked();
    expect(press).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Leave out sites" }));
    expect(press).not.toBeChecked();
    expect(press).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: "Home" }));
    fireEvent.click(await screen.findByRole("checkbox", { name: "Choose all of the home" }));
    fireEvent.click(screen.getByRole("radio", { name: "In place of what is there" }));
    expect(screen.getByText(/All of the home cannot go in place/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Put back" })).toBeDisabled();
    // Beside, it goes at once.
    fireEvent.click(screen.getByRole("radio", { name: "Beside what is there" }));
    fireEvent.click(screen.getByRole("button", { name: "Put back" }));
    await waitFor(() => expect(restore).toHaveBeenCalled());
    expect(restore.mock.calls[0]?.[0]).toMatchObject({ inPlace: false });
  });

  it("puts the data of a container app back", async () => {
    const restore = vi.fn();
    open(restore);
    await lookInside();
    const shop = await screen.findByRole("checkbox", { name: "shop" });
    expect(screen.getByRole("list", { name: "Volumes of shop" })).toHaveTextContent("data4.0 KiB");
    expect(screen.getByText(/The project no longer has it/)).toBeInTheDocument();
    fireEvent.click(shop);
    expect(screen.getByRole("list", { name: "Chosen" })).toHaveTextContent("the data of shop");
    fireEvent.click(screen.getByRole("radio", { name: "In place of what is there" }));
    fireEvent.click(screen.getByRole("button", { name: "Put back" }));
    const dialog = await screen.findByRole("dialog", { name: /in place of what is there/ });
    expect(dialog).toHaveTextContent("Container apps whose data comes back are stopped");
    fireEvent.click(within(dialog).getByRole("button", { name: "Back up and put back" }));
    const put = await screen.findByRole("region", { name: "Put back" });
    expect(put).toHaveTextContent("the data of shop");
    expect(restore.mock.calls[0]?.[0]).toMatchObject({
      inPlace: true,
      items: [{ item: { case: "containerApp", value: "shop" } }],
    });
  });

  it("downloads files, folders, databases and volumes", async () => {
    const links: string[] = [];
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      links.push(`${this.getAttribute("href")} ${this.download}`);
    });
    const download = vi.fn();
    open(undefined, [], download);
    await lookInside();
    await screen.findByRole("checkbox", { name: "shop" });
    // A link has none.
    expect(screen.queryByRole("button", { name: "Download current" })).toBeNull();
    for (const name of [
      "Download notes.txt",
      "Download sites",
      "Download all of the home",
      "Download the database alice_shop",
      "Download the volume uploads of shop",
      "Download the mailbox gone@example.com",
    ]) {
      fireEvent.click(screen.getByRole("button", { name }));
    }
    await waitFor(() => expect(links).toHaveLength(6));
    // The server names the files.
    expect(new Set(links)).toEqual(new Set(["/backups/download/t1 "]));
    expect(download.mock.calls.map((c) => c[0])).toMatchObject([
      { case: "file", value: "notes.txt" },
      { case: "file", value: "sites" },
      { case: "file", value: "" },
      { case: "database", value: { engine: "mariadb", name: "alice_shop" } },
      { case: "volume", value: { containerApp: "shop", name: "uploads" } },
      { case: "mailbox", value: "gone@example.com" },
    ]);
    click.mockRestore();

    download.mockImplementation(() => {
      throw new ConnectError("too many download links are waiting", Code.ResourceExhausted);
    });
    fireEvent.click(screen.getByRole("button", { name: "Download notes.txt" }));
    expect(await screen.findByText(/Too many download links/)).toBeInTheDocument();
  });

  it("only downloads for those who can change nothing", async () => {
    const download = vi.fn();
    const { container } = open(undefined, [], download, false);
    expect(await screen.findByText("You can take along what is in it.")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
    fireEvent.click(screen.getByRole("link", { name: "All that is in it, on one page" }));
    await screen.findByRole("list", { name: "Files in the home" });
    expect(await screen.findByText("gone@example.com")).toBeVisible();
    expect(await screen.findByText("alice_gone")).toBeVisible();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.queryByText(/put back|go beside|Email first/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Folders of anna@example.com" }));
    expect(screen.getByText("Old/2025")).toBeVisible();
    await expectAccessible(container);
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    fireEvent.click(screen.getByRole("button", { name: "Download the mailbox anna@example.com" }));
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(download.mock.calls).toMatchObject([[{ case: "mailbox", value: "anna@example.com" }]]);
    click.mockRestore();
  });

  it("says why it could not start, and keeps the choice", async () => {
    open(() => {
      throw new ConnectError("the project is being backed up", Code.FailedPrecondition);
    });
    await lookInside();
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose notes.txt" }));
    fireEvent.click(screen.getByRole("button", { name: "Put back" }));
    expect(await screen.findByText(/is being backed up/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Choose notes.txt" })).toBeChecked();
    fireEvent.click(screen.getByRole("link", { name: "Backups" }));
    expect(await screen.findByRole("group", { name: "Which day" })).toBeInTheDocument();
  });

  it("shows what was put back, and where it is", async () => {
    const entry = (id: string, state: RestoreState, more: object) =>
      create(RestoreSchema, {
        id,
        state,
        createdAt: at("2026-12-23T10:00:00Z"),
        backupAt: at("2026-12-22T02:00:00Z"),
        ...more,
      });
    const item = (value: object) => create(RestoreItemSchema, { item: value as never });
    open(undefined, [
      entry("r3", RestoreState.SUCCEEDED, {
        folder: "restored-2026-12-22-0200",
        items: [
          item({ case: "file", value: "" }),
          item({ case: "containerApp", value: "shop" }),
          item({
            case: "database",
            value: { engine: "mariadb", name: "alice_shop", to: "alice_shop_1222" },
          }),
        ],
      }),
      entry("r2", RestoreState.FAILED, { inPlace: true, problem: "Everything is as it was." }),
      entry("r1", RestoreState.INCOMPLETE, { inPlace: true }),
    ]);
    const put = await screen.findByRole("region", { name: "Put back" });
    expect(put).toHaveTextContent("all of the home");
    expect(put).toHaveTextContent("the database alice_shop, as alice_shop_1222");
    expect(put).toHaveTextContent("The files are in restored-2026-12-22-0200");
    expect(put).toHaveTextContent("The data of container apps is in container-data there.");
    expect(put).toHaveTextContent("Nobody has rights on a new database yet.");
    expect(put).toHaveTextContent("Everything is as it was.");
    expect(within(put).queryByText("Done, but not all")).toBeNull();
    fireEvent.click(within(put).getByRole("button", { name: "Show all 3" }));
    expect(within(put).getByText("Done, but not all")).toBeInTheDocument();
  });
});
