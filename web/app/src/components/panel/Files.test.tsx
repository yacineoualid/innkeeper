// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BackupFileType,
  BackupService,
  BackupState,
  type CancelUploadRequest,
  type ChangeFileModeRequest,
  type CreateDownloadRequest,
  type DeleteFileRequest,
  FileEntrySchema,
  FileService,
  FileType,
  type FindFilesRequest,
  type ListFilesRequest,
  type MakeDirectoryRequest,
  type ReadFileRequest,
  type RenameFileRequest,
  type RestoreBackupRequest,
  type SendUploadChunkRequest,
  SiteSchema,
  SiteService,
  type StartUploadRequest,
  type WriteFileRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { FileBrowser, type HeadActions } from "./files/FileBrowser.tsx";

// CodeMirror needs a real layout, which jsdom does not have: a text box
// stands in for it, with the same props.
vi.mock("./CodeEditor.tsx", async () => {
  const { useEffect, useRef } = await import("react");
  return {
    CodeEditor({
      initial,
      lineSeparator,
      label,
      onChange,
      onSave,
      handle,
    }: {
      initial: string;
      lineSeparator: string;
      label: string;
      onChange: () => void;
      onSave: () => void;
      handle: { current: { text(): string; focus(): void } | null };
    }) {
      const box = useRef<HTMLTextAreaElement>(null);
      useEffect(() => {
        handle.current = { text: () => box.current?.value ?? "", focus() {} };
      }, [handle]);
      return (
        <textarea
          ref={box}
          aria-label={label}
          data-line-separator={JSON.stringify(lineSeparator)}
          defaultValue={initial}
          onChange={onChange}
          onKeyDown={(e) => {
            if (e.key === "s" && e.ctrlKey) {
              e.preventDefault();
              onSave();
            }
          }}
        />
      );
    },
  };
});

const encode = (s: string) => new TextEncoder().encode(s);
const decode = (b: Uint8Array) => new TextDecoder().decode(b);
const when = timestampFromDate(new Date("2026-12-20T09:00:00Z"));

const entries = {
  "": [
    { name: "sites", type: FileType.DIRECTORY, mode: 0o755 },
    { name: "lost", type: FileType.DIRECTORY, mode: 0o755 },
    { name: "index.php", type: FileType.FILE, size: 26n, mode: 0o644 },
    { name: "crlf.txt", type: FileType.FILE, size: 6n, mode: 0o644 },
    { name: "logo.png", type: FileType.FILE, size: 4n, mode: 0o644 },
    { name: "data.bin", type: FileType.FILE, size: 4n, mode: 0o644 },
    { name: "wp-config.php", type: FileType.FILE, size: 900n, mode: 0o600 },
    { name: "backup.tar", type: FileType.FILE, size: 3n * 1024n * 1024n, mode: 0o600 },
    { name: "current", type: FileType.LINK, mode: 0o777, linkTarget: "releases/3" },
    { name: "php.sock", type: FileType.OTHER, mode: 0o660 },
  ],
  sites: [{ name: "blog", type: FileType.DIRECTORY, mode: 0o755 }],
  "sites/blog": [{ name: "public", type: FileType.DIRECTORY, mode: 0o755 }],
  "sites/blog/public": [{ name: "index.html", type: FileType.FILE, size: 13n, mode: 0o644 }],
} as Record<
  string,
  { name: string; type: FileType; size?: bigint; mode: number; linkTarget?: string }[]
>;

const contents: Record<string, Uint8Array> = {
  "index.php": encode("<?php\necho 'hello';\n"),
  "crlf.txt": encode("a\r\nb\r\n"),
  "logo.png": new Uint8Array([0x89, 0x50, 0x4e, 0x47]),
  "data.bin": new Uint8Array([0, 1, 2, 0xff]),
};

interface Calls {
  list: ListFilesRequest[];
  read: ReadFileRequest[];
  write: WriteFileRequest[];
  mkdir: MakeDirectoryRequest[];
  rename: RenameFileRequest[];
  mode: ChangeFileModeRequest[];
  remove: DeleteFileRequest[];
  start: StartUploadRequest[];
  chunks: SendUploadChunkRequest[];
  cancels: CancelUploadRequest[];
  downloads: CreateDownloadRequest[];
  finds: FindFilesRequest[];
  restores: RestoreBackupRequest[];
}

/** How the fake server takes transfers. */
interface TransferOptions {
  /** Chunks wait for it. */
  holdChunks?: Promise<void>;
  refuseDownload?: boolean;
  /** There are two backups, of which only the older one has the file. */
  backups?: boolean;
  /** Without sites, it begins with all files. */
  sites?: boolean;
}

function api(refuseRename = false, transfers: TransferOptions = {}) {
  const calls: Calls = {
    list: [],
    read: [],
    write: [],
    mkdir: [],
    rename: [],
    mode: [],
    remove: [],
    start: [],
    chunks: [],
    cancels: [],
    downloads: [],
    finds: [],
    restores: [],
  };
  const sizes = new Map<string, bigint>();
  const transport = createRouterTransport(({ service }) => {
    service(FileService, {
      listFiles(req) {
        calls.list.push(req);
        const got = entries[req.path];
        if (!got) throw new ConnectError("no such file or folder", Code.NotFound);
        return {
          path: req.path,
          home: "/home/alice",
          entries: got.map((e) => create(FileEntrySchema, { ...e, modified: when })),
        };
      },
      readFile(req) {
        calls.read.push(req);
        return { content: contents[req.path] ?? new Uint8Array(), mode: 0o644, modified: when };
      },
      writeFile(req) {
        calls.write.push(req);
        return {};
      },
      makeDirectory(req) {
        calls.mkdir.push(req);
        if (entries[req.path]) {
          throw new ConnectError(
            "a file or folder of that name is there already",
            Code.InvalidArgument,
          );
        }
        return {};
      },
      renameFile(req) {
        calls.rename.push(req);
        if (refuseRename) {
          throw new ConnectError(
            "a file or folder of that name is there already",
            Code.InvalidArgument,
          );
        }
        return {};
      },
      changeFileMode(req) {
        calls.mode.push(req);
        return {};
      },
      deleteFile(req) {
        calls.remove.push(req);
        return {};
      },
      startUpload(req) {
        calls.start.push(req);
        const uploadId = `u${calls.start.length}`;
        sizes.set(uploadId, req.size);
        return { uploadId, done: req.size === 0n };
      },
      async sendUploadChunk(req) {
        calls.chunks.push(req);
        await transfers.holdChunks;
        const received = req.offset + BigInt(req.data.length);
        return { received, done: received === sizes.get(req.uploadId) };
      },
      cancelUpload(req) {
        calls.cancels.push(req);
        return {};
      },
      createDownload(req) {
        calls.downloads.push(req);
        if (transfers.refuseDownload) {
          throw new ConnectError("the project's server is not connected", Code.FailedPrecondition);
        }
        return { url: "/files/download/t1" };
      },
      findFiles(req) {
        calls.finds.push(req);
        const all = [
          { path: "sites/blog/public/index.html", type: FileType.FILE },
          { path: "sites/blog", type: FileType.DIRECTORY },
        ].filter((f) => f.path.split("/").at(-1)?.includes(req.name));
        return {
          files: all.map(({ path, type }) => ({
            path,
            entry: { name: path.split("/").at(-1), type, size: 13n },
          })),
          more: req.name === "i",
        };
      },
    });
    service(BackupService, {
      listBackups: () => ({
        backups: transfers.backups
          ? [
              {
                id: "b2",
                state: BackupState.SUCCEEDED,
                startedAt: timestampFromDate(new Date("2026-12-21T02:00:00Z")),
              },
              {
                id: "b1",
                state: BackupState.SUCCEEDED,
                startedAt: timestampFromDate(new Date("2026-12-19T02:00:00Z")),
              },
            ]
          : [],
      }),
      listBackupFiles: (req) => ({
        files:
          req.backupId === "b1"
            ? [{ name: "index.php", type: BackupFileType.FILE, size: 2048n, modifiedAt: when }]
            : [],
      }),
      createBackupDownload: () => ({ url: "/backups/download/t2" }),
      restoreBackup(req) {
        calls.restores.push(req);
        return {};
      },
    });
    service(SiteService, {
      listSites: () => ({
        sites: transfers.sites
          ? [create(SiteSchema, { name: "blog", documentRoot: "/home/alice/sites/blog/public" })]
          : [],
      }),
    });
  });
  return { calls, transport };
}

/** The head of the page, with what one can do in the open folder. */
const head = (a?: HeadActions) => (
  <>
    <h1>Files</h1>
    {a && (
      <>
        <button type="button" onClick={() => a.onNew("new-folder")}>
          New folder
        </button>
        <button type="button" onClick={() => a.onNew("new-file")}>
          New file
        </button>
      </>
    )}
  </>
);

async function browse(refuseRename = false, transfers: TransferOptions = {}) {
  const a = api(refuseRename, transfers);
  renderWithApi(<FileBrowser projectId="a1" head={head} />, a.transport);
  await screen.findByRole("table", {
    name: transfers.sites ? "Files in sites/blog/public" : "Files in the home",
  });
  return a.calls;
}

/** Chooses something of the list, which shows at the side. */
async function choose(name: string, what = "file") {
  fireEvent.click(await screen.findByRole("button", { name: `${name}, ${what}` }));
  return within(await screen.findByRole("region", { name }));
}
/** What one does with what is chosen. Beside its name stands what holds now. */
const does = (what: RegExp) => fireEvent.click(screen.getByRole("button", { name: what }));

describe("the files of a project", () => {
  it("begin with the first site, and lead to all of them", async () => {
    const calls = await browse(false, { sites: true });
    const places = within(screen.getByRole("navigation", { name: "Places" }));
    expect(places.getByRole("button", { name: "blog" })).toHaveAttribute(
      "aria-current",
      "location",
    );
    const steps = within(screen.getByRole("navigation", { name: "Folder" }));
    expect(steps.getAllByRole("listitem").map((l) => l.textContent)).toEqual(["blog", "public"]);
    await expectAccessible();
    fireEvent.click(places.getByRole("button", { name: "All files" }));
    await screen.findByRole("table", { name: "Files in the home" });
    expect(calls.list.at(-1)?.path).toBe("");
  });

  it("open folder by folder", async () => {
    await browse();
    const table = screen.getByRole("table", { name: "Files in the home" });
    expect(within(table).getByText("→ releases/3")).toBeInTheDocument();
    fireEvent.click(within(table).getByRole("button", { name: "sites, folder" }));
    await screen.findByRole("table", { name: "Files in sites" });
    const crumbs = screen.getByRole("navigation", { name: "Folder" });
    expect(within(crumbs).getByText("sites")).toHaveAttribute("aria-current", "location");
    // The open folder itself is at the side, as long as nothing of it is chosen.
    expect(await screen.findByText(/^1 folder\. Changed /)).toBeVisible();
    fireEvent.click(within(crumbs).getByRole("button", { name: "All files" }));
    await screen.findByRole("table", { name: "Files in the home" });
  });

  it("show one at the side, with its beginning, but nothing of passwords", async () => {
    const calls = await browse();
    const side = await choose("index.php");
    expect(await side.findByText(/echo 'hello'/)).toBeVisible();
    expect(side.getByText(/^26 B\. Changed /)).toBeVisible();
    await expectAccessible();
    const picture = await choose("logo.png");
    expect(await picture.findByRole("img", { name: "logo.png" })).toHaveAttribute(
      "src",
      "data:image/png;base64,iVBORw==",
    );
    expect(picture.queryByRole("button", { name: "Edit" })).toBeNull();
    // Large ones are not read for it.
    await choose("backup.tar");
    const secret = await choose("wp-config.php");
    expect(secret.getByText(/have passwords in them/)).toBeVisible();
    expect(calls.read.map((r) => [r.path, r.picture])).toEqual([
      ["index.php", false],
      ["logo.png", true],
    ]);
  });

  it("are found by their name, wherever they are", async () => {
    const calls = await browse();
    const field = screen.getByRole("searchbox", { name: "Find a file in All files" });
    fireEvent.change(field, { target: { value: "index" } });
    const found = await screen.findByRole("list", { name: "Found files" });
    expect(found).toHaveTextContent("index.htmlsites/blog/public13 B");
    expect(screen.getByText("One is called so.")).toBeVisible();
    await expectAccessible();
    fireEvent.click(within(found).getByRole("button", { name: "index.html" }));
    await screen.findByRole("table", { name: "Files in sites/blog/public" });
    expect(await screen.findByRole("region", { name: "index.html" })).toBeVisible();
    expect(calls.finds).toEqual([expect.objectContaining({ path: "", name: "index" })]);
  });

  it("can be put back to how they were", async () => {
    const calls = await browse(false, { backups: true });
    const side = await choose("index.php");
    // It is older than the last backup.
    expect(await side.findByText(/^The copy of .* has it$/)).toBeVisible();
    fireEvent.click(side.getByRole("button", { name: /^As it was before/ }));
    expect(await side.findByText("It was not there then.")).toBeVisible();
    fireEvent.change(side.getByLabelText("As it was"), { target: { value: "b1" } });
    expect(await side.findByText(/^It had 2\.0 KiB then, and was from /)).toBeVisible();
    await expectAccessible();
    fireEvent.click(side.getByRole("button", { name: "Put it back" }));
    expect(await side.findByText(/^It is being put back/)).toBeVisible();
    expect(calls.restores[0]).toMatchObject({
      backupId: "b1",
      inPlace: true,
      items: [{ item: { case: "file", value: "index.php" } }],
    });
  });

  it("opens, edits and saves a text file", async () => {
    const calls = await browse();
    await choose("index.php");
    does(/^Edit$/);
    const editor = await screen.findByRole("textbox", { name: "Contents of index.php" });
    expect(calls.read.at(-1)).toMatchObject({ projectId: "a1", path: "index.php" });
    expect(editor).toHaveValue("<?php\necho 'hello';\n");
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();

    fireEvent.change(editor, { target: { value: "<?php\necho 'bonjour';\n" } });
    expect(screen.getByRole("status")).toHaveTextContent("Unsaved changes");
    fireEvent.click(save);
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Saved"));
    expect(calls.write).toHaveLength(1);
    expect(calls.write[0]).toMatchObject({ projectId: "a1", path: "index.php", create: false });
    expect(decode(calls.write[0]?.content ?? new Uint8Array())).toBe("<?php\necho 'bonjour';\n");

    // Ctrl-S saves too.
    fireEvent.change(editor, { target: { value: "<?php\n" } });
    fireEvent.keyDown(editor, { key: "s", ctrlKey: true });
    await waitFor(() => expect(calls.write).toHaveLength(2));
    await expectAccessible();

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    await screen.findByRole("table", { name: "Files in the home" });
  });

  it("keeps a file's line endings", async () => {
    await browse();
    await choose("crlf.txt");
    does(/^Edit$/);
    const editor = await screen.findByRole("textbox", { name: "Contents of crlf.txt" });
    expect(editor).toHaveAttribute("data-line-separator", JSON.stringify("\r\n"));
  });

  it("does not open a file that is not text or too large", async () => {
    const calls = await browse();
    await choose("data.bin");
    does(/^Edit$/);
    expect(await screen.findByText(/is not UTF-8 text/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    const large = await choose("backup.tar");
    expect(large.queryByRole("button", { name: "Edit" })).toBeNull();
    expect(large.getByRole("button", { name: "Download" })).toBeVisible();
    expect(calls.read.every((q) => q.path === "data.bin")).toBe(true);
  });

  it("asks before it discards changes", async () => {
    await browse();
    await choose("index.php");
    does(/^Edit$/);
    const editor = await screen.findByRole("textbox", { name: "Contents of index.php" });
    fireEvent.change(editor, { target: { value: "changed" } });
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    const dialog = await screen.findByRole("dialog", { name: "It is not saved yet" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Stay here" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("textbox", { name: "Contents of index.php" })).toHaveValue("changed");

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    fireEvent.click(
      within(await screen.findByRole("dialog")).getByRole("button", { name: "Go without it" }),
    );
    await screen.findByRole("table", { name: "Files in the home" });
  });

  it("makes folders and files", async () => {
    const calls = await browse();
    fireEvent.click(screen.getByRole("button", { name: "New folder" }));
    let dialog = await screen.findByRole("dialog", { name: "New folder" });
    const name = within(dialog).getByRole("textbox", { name: "Name" });
    fireEvent.change(name, { target: { value: "a/b" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create folder" }));
    expect(await within(dialog).findByText("A name cannot contain a slash.")).toBeInTheDocument();
    expect(calls.mkdir).toHaveLength(0);
    fireEvent.change(name, { target: { value: "uploads" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create folder" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.mkdir[0]).toMatchObject({ projectId: "a1", path: "uploads" });

    // A new file opens in the editor.
    fireEvent.click(screen.getByRole("button", { name: "New file" }));
    dialog = await screen.findByRole("dialog", { name: "New file" });
    await expectAccessible();
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Name" }), {
      target: { value: ".htaccess" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create file" }));
    await screen.findByRole("textbox", { name: "Contents of .htaccess" });
    expect(calls.write[0]).toMatchObject({ path: ".htaccess", create: true });
    expect(calls.write[0]?.content).toHaveLength(0);
  });

  it("renames, changes permissions and deletes", async () => {
    const calls = await browse();
    await choose("index.php");
    does(/^Rename, or move/);
    let dialog = await screen.findByRole("dialog", { name: "Rename or move index.php" });
    const to = within(dialog).getByRole("textbox", { name: "New path" });
    expect(to).toHaveValue("index.php");
    fireEvent.change(to, { target: { value: "../bob/index.php" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Rename" }));
    expect(await within(dialog).findByText("A path cannot go up with “..”.")).toBeInTheDocument();
    fireEvent.change(to, { target: { value: "sites//index.php" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Rename" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.rename[0]).toMatchObject({ from: "index.php", to: "sites/index.php" });
    // One goes along to where it is now.
    await screen.findByRole("table", { name: "Files in sites" });
    fireEvent.click(screen.getByRole("button", { name: "All files" }));

    await choose("index.php");
    does(/^Who may read and change it/);
    dialog = await screen.findByRole("dialog", { name: "Permissions of index.php" });
    const mode = within(dialog).getByRole("textbox", { name: "Permissions" });
    expect(mode).toHaveValue("644");
    fireEvent.change(mode, { target: { value: "4755" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Change permissions" }));
    expect(await within(dialog).findByText(/Enter three octal digits/)).toBeInTheDocument();
    fireEvent.change(mode, { target: { value: "600" } });
    expect(within(dialog).getByText(/That is rw-------/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Change permissions" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.mode[0]).toMatchObject({ path: "index.php", mode: 0o600 });

    // A link has no permissions of its own.
    const link = await choose("current", "link");
    expect(link.getByText(/^A link to releases\/3/)).toBeVisible();
    expect(link.queryByRole("button", { name: /^Who may/ })).toBeNull();

    // A folder opens, and what one does with it is at the side.
    fireEvent.click(screen.getByRole("button", { name: "sites, folder" }));
    await screen.findByRole("table", { name: "Files in sites" });
    await screen.findByText("Delete");
    does(/^Delete/);
    dialog = await screen.findByRole("dialog", { name: "Delete sites?" });
    expect(dialog).toHaveTextContent("and everything in it will be deleted");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete folder" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.remove[0]).toMatchObject({ path: "sites", recursive: true });

    await screen.findByRole("table", { name: "Files in the home" });
    await choose("index.php");
    does(/^Delete/);
    dialog = await screen.findByRole("dialog", { name: "Delete index.php?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete file" }));
    await waitFor(() => expect(calls.remove).toHaveLength(2));
    expect(calls.remove[1]).toMatchObject({ path: "index.php", recursive: false });
  });

  it("shows the server's refusals", async () => {
    await browse(true);
    await choose("index.php");
    does(/^Rename, or move/);
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByRole("textbox", { name: "New path" }), {
      target: { value: "sites" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Rename" }));
    expect(
      await within(dialog).findByText("A file or folder of that name is there already."),
    ).toBeInTheDocument();
  });

  it("says when a folder cannot be listed", async () => {
    await browse();
    fireEvent.click(screen.getByRole("button", { name: "lost, folder" }));
    expect(await screen.findByText("No such file or folder.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    await screen.findByRole("table", { name: "Files in the home" });
  });

  it("uploads files, and asks before it replaces one", async () => {
    const calls = await browse();
    const listed = calls.list.length;
    const picker = screen.getByLabelText("Files to upload");
    fireEvent.change(picker, {
      target: { files: [new File(["hello"], "hello.txt"), new File(["<?php"], "index.php")] },
    });
    const uploads = await screen.findByRole("list", { name: "Uploads" });
    await waitFor(() => expect(within(uploads).getByText("Uploaded")).toBeInTheDocument());
    expect(calls.start[0]).toMatchObject({
      projectId: "a1",
      path: "hello.txt",
      size: 5n,
      replace: false,
    });
    expect(calls.chunks[0]).toMatchObject({ uploadId: "u1", offset: 0n });
    expect(decode(calls.chunks[0]?.data ?? new Uint8Array())).toBe("hello");
    await waitFor(() => expect(calls.list.length).toBeGreaterThan(listed));

    // index.php is there: nothing is sent until the person says so.
    expect(within(uploads).getByText("A file of this name is there.")).toBeInTheDocument();
    expect(calls.start).toHaveLength(1);
    await expectAccessible();
    fireEvent.click(within(uploads).getByRole("button", { name: "Replace index.php" }));
    await waitFor(() => expect(within(uploads).getAllByText("Uploaded")).toHaveLength(2));
    expect(calls.start[1]).toMatchObject({ path: "index.php", replace: true });

    fireEvent.click(screen.getByRole("button", { name: "Clear finished" }));
    expect(screen.queryByRole("list", { name: "Uploads" })).toBeNull();
  });

  it("refuses a file larger than 4 GiB before sending it", async () => {
    const calls = await browse();
    const huge = new File(["x"], "disk.img");
    Object.defineProperty(huge, "size", { value: 5 * 1024 ** 3 });
    fireEvent.change(screen.getByLabelText("Files to upload"), { target: { files: [huge] } });
    expect(await screen.findByText(/upload files of at most 4 GiB/)).toBeInTheDocument();
    expect(calls.start).toHaveLength(0);
  });

  it("shows an upload's progress, and cancels it", async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const calls = await browse(false, { holdChunks: held });
    const big = new File([new Uint8Array(1.5 * 1024 * 1024)], "photo.jpg");
    fireEvent.change(screen.getByLabelText("Files to upload"), {
      target: { files: [big, new File(["b"], "b.txt")] },
    });
    const bar = await screen.findByRole("progressbar", { name: "Uploading photo.jpg" });
    expect(bar).toHaveAttribute("aria-valuetext", "0 B of 1.5 MiB");
    // The second waits its turn; cancelled, it is never sent.
    fireEvent.click(screen.getByRole("button", { name: "Cancel b.txt" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel photo.jpg" }));
    release();
    const uploads = screen.getByRole("list", { name: "Uploads" });
    await waitFor(() => expect(within(uploads).getAllByText("Cancelled")).toHaveLength(2));
    expect(calls.cancels).toEqual([expect.objectContaining({ uploadId: "u1" })]);
    expect(calls.start.map((r) => r.path)).toEqual(["photo.jpg"]);
  });

  it("takes files and whole folders that are dropped, and asks before it replaces what is there", async () => {
    const calls = await browse();
    const at = (name: string) => new File(["hi"], name);
    const fileEntry = (name: string) => ({
      isDirectory: false,
      isFile: true,
      name,
      file: (done: (f: File) => void) => done(at(name)),
    });
    const folderEntry = (name: string, inside: unknown[]) => ({
      isDirectory: true,
      isFile: false,
      name,
      createReader: () => {
        const left = [inside, []];
        return { readEntries: (done: (e: unknown[]) => void) => done(left.shift() ?? []) };
      },
    });
    const items = [
      fileEntry("dropped.txt"),
      folderEntry("sites", [
        folderEntry("blog", [folderEntry("public", [fileEntry("index.html")])]),
        fileEntry("new.css"),
      ]),
    ];
    calls.mkdir.length = 0;
    fireEvent.drop(screen.getByRole("region", { name: "File manager" }), {
      dataTransfer: {
        types: ["Files"],
        items: items.map((e) => ({
          kind: "file",
          getAsFile: () => at(e.name),
          webkitGetAsEntry: () => e,
        })),
      },
    });
    const uploads = await screen.findByRole("list", { name: "Uploads" });
    await waitFor(() => expect(within(uploads).getAllByText("Uploaded")).toHaveLength(2));
    expect(calls.mkdir.map((m) => m.path)).toEqual(["sites", "sites/blog", "sites/blog/public"]);
    expect(calls.start.map((q) => q.path).sort()).toEqual(["dropped.txt", "sites/new.css"]);
    expect(within(uploads).getByRole("button", { name: "Replace index.html" })).toBeInTheDocument();
  });

  it("downloads a file through a link that works once", async () => {
    const clicked: { href: string; download: string }[] = [];
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      clicked.push({ href: this.getAttribute("href") ?? "", download: this.download });
    });
    try {
      const calls = await browse();
      await choose("index.php");
      does(/^Download$/);
      await waitFor(() => expect(clicked).toHaveLength(1));
      expect(calls.downloads[0]).toMatchObject({ projectId: "a1", path: "index.php" });
      expect(clicked[0]).toEqual({ href: "/files/download/t1", download: "index.php" });

      // A folder comes as a ZIP file, which the server names. A link has none.
      const link = await choose("current", "link");
      expect(link.queryByRole("button", { name: /^Download/ })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "sites, folder" }));
      fireEvent.click(await screen.findByRole("button", { name: "Download it (ZIP)" }));
      await waitFor(() => expect(clicked).toHaveLength(2));
      expect(calls.downloads[1]).toMatchObject({ path: "sites", folder: true });
      expect(clicked[1]?.download).toBe("");
    } finally {
      click.mockRestore();
    }
  });

  it("says why a download did not start", async () => {
    await browse(false, { refuseDownload: true });
    await choose("index.php");
    does(/^Download$/);
    expect(await screen.findByText("The project's server is not connected.")).toBeInTheDocument();
  });
});
