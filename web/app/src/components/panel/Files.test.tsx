// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CancelUploadRequest,
  type ChangeFileModeRequest,
  type CreateDownloadRequest,
  type DeleteFileRequest,
  FileEntrySchema,
  FileService,
  FileType,
  type ListFilesRequest,
  type MakeDirectoryRequest,
  type ReadFileRequest,
  type RenameFileRequest,
  type SendUploadChunkRequest,
  SiteSchema,
  SiteService,
  type StartUploadRequest,
  type WriteFileRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { FilesCard } from "./Files.tsx";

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
    { name: "index.php", type: FileType.FILE, size: 26n, mode: 0o644 },
    { name: "crlf.txt", type: FileType.FILE, size: 6n, mode: 0o644 },
    { name: "logo.png", type: FileType.FILE, size: 4n, mode: 0o644 },
    { name: "backup.tar", type: FileType.FILE, size: 3n * 1024n * 1024n, mode: 0o600 },
    { name: "current", type: FileType.LINK, mode: 0o777, linkTarget: "releases/3" },
    { name: "php.sock", type: FileType.OTHER, mode: 0o660 },
  ],
  sites: [{ name: "blog", type: FileType.DIRECTORY, mode: 0o755 }],
  "sites/blog/public": [{ name: "index.html", type: FileType.FILE, size: 13n, mode: 0o644 }],
} as Record<
  string,
  { name: string; type: FileType; size?: bigint; mode: number; linkTarget?: string }[]
>;

const contents: Record<string, Uint8Array> = {
  "index.php": encode("<?php\necho 'hello';\n"),
  "crlf.txt": encode("a\r\nb\r\n"),
  "logo.png": new Uint8Array([0x89, 0x50, 0x4e, 0x47]),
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
}

/** How the fake server takes transfers. */
interface TransferOptions {
  /** Chunks wait for it. */
  holdChunks?: Promise<void>;
  refuseDownload?: boolean;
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
    });
    service(SiteService, {
      listSites: () => ({
        sites: [
          create(SiteSchema, { name: "blog", documentRoot: "/home/alice/sites/blog/public" }),
        ],
      }),
    });
  });
  return { calls, transport };
}

async function browse(refuseRename = false, transfers: TransferOptions = {}) {
  const a = api(refuseRename, transfers);
  renderWithApi(<FilesCard projectId="a1" canManage />, a.transport);
  fireEvent.click(await screen.findByRole("button", { name: "Browse files" }));
  await screen.findByRole("table", { name: "Files in the home" });
  return a.calls;
}

function openMenu(name: string) {
  fireEvent.keyDown(screen.getByRole("button", { name: `Actions for ${name}` }), { key: "Enter" });
}

describe("FilesCard", () => {
  it("is for managers only, and asks the server nothing until opened", async () => {
    const a = api();
    const { unmount } = renderWithApi(<FilesCard projectId="a1" canManage={false} />, a.transport);
    expect(screen.queryByRole("heading", { name: "Files" })).toBeNull();
    unmount();
    renderWithApi(<FilesCard projectId="a1" canManage />, a.transport);
    expect(await screen.findByRole("button", { name: "Browse files" })).toBeInTheDocument();
    expect(a.calls.list).toHaveLength(0);
  });

  it("browses folders, with the sites as shortcuts", async () => {
    const calls = await browse();
    expect(calls.list[0]).toMatchObject({ projectId: "a1", path: "" });
    const table = screen.getByRole("table", { name: "Files in the home" });
    expect(within(table).getByRole("button", { name: "sites, folder" })).toBeInTheDocument();
    expect(within(table).getByRole("button", { name: "index.php, file" })).toBeInTheDocument();
    expect(within(table).getByText("→ releases/3")).toBeInTheDocument();
    expect(within(table).getByText("php.sock")).toBeInTheDocument();
    expect(within(table).queryByRole("button", { name: "php.sock, special file" })).toBeNull();
    expect(within(table).getByText("rw-------", { selector: "td" })).toBeInTheDocument();
    await expectAccessible();

    fireEvent.click(within(table).getByRole("button", { name: "sites, folder" }));
    await screen.findByRole("table", { name: "Files in sites" });
    const crumbs = screen.getByRole("navigation", { name: "Folder" });
    expect(within(crumbs).getByText("sites")).toHaveAttribute("aria-current", "location");
    fireEvent.click(within(crumbs).getByRole("button", { name: "Home" }));
    await screen.findByRole("table", { name: "Files in the home" });

    fireEvent.click(await screen.findByRole("button", { name: "blog" }));
    await screen.findByRole("table", { name: "Files in sites/blog/public" });
    expect(calls.list.at(-1)?.path).toBe("sites/blog/public");
  });

  it("opens, edits and saves a text file", async () => {
    const calls = await browse();
    fireEvent.click(screen.getByRole("button", { name: "index.php, file" }));
    const editor = await screen.findByRole("textbox", { name: "Contents of index.php" });
    expect(calls.read[0]).toMatchObject({ projectId: "a1", path: "index.php" });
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
    fireEvent.click(screen.getByRole("button", { name: "crlf.txt, file" }));
    const editor = await screen.findByRole("textbox", { name: "Contents of crlf.txt" });
    expect(editor).toHaveAttribute("data-line-separator", JSON.stringify("\r\n"));
  });

  it("does not open a file that is not text or too large", async () => {
    const calls = await browse();
    fireEvent.click(screen.getByRole("button", { name: "logo.png, file" }));
    expect(await screen.findByText(/is not UTF-8 text/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));

    fireEvent.click(await screen.findByRole("button", { name: "backup.tar, file" }));
    expect(await screen.findByText(/This file has 3.0 MiB/)).toBeInTheDocument();
    expect(calls.read.map((r) => r.path)).toEqual(["logo.png"]);
  });

  it("asks before it discards changes", async () => {
    await browse();
    fireEvent.click(screen.getByRole("button", { name: "index.php, file" }));
    const editor = await screen.findByRole("textbox", { name: "Contents of index.php" });
    fireEvent.change(editor, { target: { value: "changed" } });
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    const dialog = await screen.findByRole("dialog", { name: "Discard your changes?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("textbox", { name: "Contents of index.php" })).toHaveValue("changed");

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    fireEvent.click(
      within(await screen.findByRole("dialog")).getByRole("button", { name: "Discard changes" }),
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
    openMenu("index.php");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Rename or move" }));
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

    openMenu("index.php");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Permissions" }));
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
    openMenu("current");
    await screen.findByRole("menuitem", { name: "Rename or move" });
    expect(screen.queryByRole("menuitem", { name: "Permissions" })).toBeNull();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

    openMenu("sites");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
    dialog = await screen.findByRole("dialog", { name: "Delete sites?" });
    expect(dialog).toHaveTextContent("and everything in it will be deleted");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete folder" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.remove[0]).toMatchObject({ path: "sites", recursive: true });

    openMenu("index.php");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
    dialog = await screen.findByRole("dialog", { name: "Delete index.php?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete file" }));
    await waitFor(() => expect(calls.remove).toHaveLength(2));
    expect(calls.remove[1]).toMatchObject({ path: "index.php", recursive: false });
  });

  it("shows the server's refusals", async () => {
    await browse(true);
    openMenu("index.php");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Rename or move" }));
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
    fireEvent.click(screen.getByRole("button", { name: "current, link" }));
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

  it("takes files dropped on it, and leaves folders out", async () => {
    const calls = await browse();
    const file = new File(["hi"], "dropped.txt");
    const folder = new File([], "assets");
    fireEvent.drop(screen.getByRole("region", { name: "File manager" }), {
      dataTransfer: {
        types: ["Files"],
        files: [file, folder],
        items: [
          { kind: "file", getAsFile: () => file, webkitGetAsEntry: () => ({ isDirectory: false }) },
          {
            kind: "file",
            getAsFile: () => folder,
            webkitGetAsEntry: () => ({ isDirectory: true }),
          },
        ],
      },
    });
    await waitFor(() => expect(calls.start).toHaveLength(1));
    expect(calls.start[0]?.path).toBe("dropped.txt");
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
      openMenu("index.php");
      fireEvent.click(await screen.findByRole("menuitem", { name: "Download" }));
      await waitFor(() => expect(clicked).toHaveLength(1));
      expect(calls.downloads[0]).toMatchObject({ projectId: "a1", path: "index.php" });
      expect(clicked[0]).toEqual({ href: "/files/download/t1", download: "index.php" });

      // Folders and links have no download.
      openMenu("sites");
      await screen.findByRole("menuitem", { name: "Rename or move" });
      expect(screen.queryByRole("menuitem", { name: "Download" })).toBeNull();
    } finally {
      click.mockRestore();
    }
  });

  it("says why a download did not start", async () => {
    await browse(false, { refuseDownload: true });
    openMenu("index.php");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Download" }));
    expect(await screen.findByText("The project's server is not connected.")).toBeInTheDocument();
  });
});
