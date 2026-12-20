// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type FileEntry, FileService, FileType, SiteService } from "@innkeeper/api";
import {
  Button,
  Card,
  Dialog,
  DialogClose,
  Field,
  Menu,
  MenuItem,
  Notice,
  PrimaryButton,
} from "@innkeeper/ui";
import {
  ChevronRight,
  Download,
  File,
  FilePlus,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  KeyRound,
  Link2,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Trash2,
  Upload,
} from "lucide-react";
import {
  type DragEvent,
  type FormEvent,
  lazy,
  type ReactNode,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  baseName,
  breadcrumbs,
  checkFileName,
  checkFilePath,
  cleanPath,
  decodeText,
  encodeText,
  joinPath,
  languageFor,
  maxEditorBytes,
  maxTransferBytes,
  modeOctal,
  modeString,
  parentPath,
  parseMode,
  relativeTo,
} from "../../lib/files.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import type { CodeEditorHandle } from "./CodeEditor.tsx";
import { UploadList, useUploads } from "./Uploads.tsx";

const CodeEditor = lazy(() => import("./CodeEditor.tsx").then((m) => ({ default: m.CodeEditor })));

/**
 * The project's files, as its user on its server, in its cage (ADR-0024,
 * decision 6). Only people who manage the project see it. Nothing reaches
 * the server until they open it.
 */
export function FilesCard({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const [opened, setOpened] = useState(false);
  if (!canManage) return null;
  return (
    <Card title="Files">
      {opened ? (
        <FileBrowser projectId={projectId} />
      ) : (
        <div className="flex flex-col items-start gap-3">
          <p className="text-sm text-fg-muted">
            The project's files, as its user, in its sandbox: upload and download, open and edit
            text files, make folders, rename, delete and change permissions. Changes are recorded in
            the audit log.
          </p>
          <Button onClick={() => setOpened(true)}>
            <FolderOpen aria-hidden size={14} />
            Browse files
          </Button>
        </div>
      )}
    </Card>
  );
}

/** What a dialog of the browser does. */
type Action =
  | { kind: "new-file" }
  | { kind: "new-folder" }
  | { kind: "rename"; entry: FileEntry }
  | { kind: "mode"; entry: FileEntry }
  | { kind: "delete"; entry: FileEntry };

function FileBrowser({ projectId }: { projectId: string }) {
  const [path, setPath] = useState("");
  const [editing, setEditing] = useState<{ path: string; size: bigint }>();
  const [action, setAction] = useState<Action>();
  const transport = useTransport();
  const list = useQuery(FileService.method.listFiles, { projectId, path });
  const sites = useQuery(SiteService.method.listSites, { projectId });
  const refetch = list.refetch;
  const uploads = useUploads(
    projectId,
    useCallback(() => void refetch(), [refetch]),
  );
  const picker = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const [downloadError, setDownloadError] = useState<string>();
  const home = list.data?.home;
  const shortcuts = useMemo(() => {
    if (!home) return [];
    return (sites.data?.sites ?? []).flatMap((s) => {
      const rel = relativeTo(home, s.documentRoot);
      return rel === undefined ? [] : [{ name: s.name, path: rel }];
    });
  }, [home, sites.data]);

  if (editing) {
    return (
      <FileEditor
        projectId={projectId}
        path={editing.path}
        size={editing.size}
        onClose={() => {
          setEditing(undefined);
          void list.refetch();
        }}
      />
    );
  }

  const entries = list.data?.entries ?? [];
  const here = list.data ? list.data.path : path;
  const open = (e: FileEntry) => {
    const p = joinPath(here, e.name);
    if (e.type === FileType.FILE) setEditing({ path: p, size: e.size });
    else setPath(p);
  };
  const upload = (files: File[]) => {
    if (files.length > 0) uploads.add(files, here, new Set(entries.map((e) => e.name)));
  };
  // A browser saves a file only from a navigation: a link the panel asked
  // for, which works once (ADR-0024, decision 6).
  const download = async (e: FileEntry) => {
    setDownloadError(undefined);
    try {
      const d = await createClient(FileService, transport).createDownload({
        projectId,
        path: joinPath(here, e.name),
      });
      const a = document.createElement("a");
      a.href = d.url;
      a.download = e.name;
      document.body.append(a);
      a.click();
      a.remove();
    } catch (err) {
      setDownloadError(errorMessage(err));
    }
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    const files: File[] = [];
    const items = Array.from(e.dataTransfer.items ?? []);
    if (items.length > 0) {
      for (const item of items) {
        // A dropped folder comes as a file of no size: it is left out.
        if (item.kind !== "file" || item.webkitGetAsEntry?.()?.isDirectory) continue;
        const f = item.getAsFile();
        if (f) files.push(f);
      }
    } else {
      files.push(...Array.from(e.dataTransfer.files));
    }
    upload(files);
  };
  return (
    // Dropping files is the mouse's way to upload; Upload is the keyboard's.
    <section
      aria-label="File manager"
      className={`flex flex-col gap-4 rounded-lg ${dragging ? "outline-2 outline-offset-4 outline-focus outline-dashed" : ""}`}
      onDragOver={(e) => {
        if (!list.data || !e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={onDrop}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <nav aria-label="Folder" className="min-w-0">
          <ol className="flex flex-wrap items-center gap-1 text-sm">
            {breadcrumbs(here).map((c, i, all) => (
              <li key={c.path} className="flex items-center gap-1">
                {i > 0 && <ChevronRight aria-hidden size={14} className="text-fg-muted" />}
                {i === all.length - 1 ? (
                  <span aria-current="location" className="font-medium break-all">
                    {c.label}
                  </span>
                ) : (
                  <button
                    type="button"
                    onClick={() => setPath(c.path)}
                    className="rounded break-all text-primary-fg underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-focus"
                  >
                    {c.label}
                  </button>
                )}
              </li>
            ))}
          </ol>
        </nav>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => picker.current?.click()} disabled={!list.data}>
            <Upload aria-hidden size={14} />
            Upload
          </Button>
          <input
            ref={picker}
            type="file"
            multiple
            hidden
            aria-label="Files to upload"
            onChange={(e) => {
              upload(Array.from(e.target.files ?? []));
              e.target.value = "";
            }}
          />
          <Button onClick={() => setAction({ kind: "new-file" })} disabled={!list.data}>
            <FilePlus aria-hidden size={14} />
            New file
          </Button>
          <Button onClick={() => setAction({ kind: "new-folder" })} disabled={!list.data}>
            <FolderPlus aria-hidden size={14} />
            New folder
          </Button>
          <Button
            variant="ghost"
            aria-label="Refresh"
            busy={list.isFetching}
            onClick={() => void list.refetch()}
          >
            {!list.isFetching && <RefreshCw aria-hidden size={14} />}
          </Button>
        </div>
      </div>

      {shortcuts.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="text-fg-muted">Sites:</span>
          {shortcuts.map((s) => (
            <Button key={s.name} size="sm" variant="ghost" onClick={() => setPath(s.path)}>
              <Folder aria-hidden size={14} />
              {s.name}
            </Button>
          ))}
        </div>
      )}

      {dragging && (
        <p className="text-sm font-medium text-primary-fg">
          Drop files to upload them to {here === "" ? "the home" : here}.
        </p>
      )}
      <UploadList uploads={uploads} />
      {downloadError && <Notice tone="danger">{downloadError}</Notice>}
      {list.error && (
        <div className="flex flex-col items-start gap-2">
          <Notice tone="danger">{errorMessage(list.error)}</Notice>
          {path !== "" && <Button onClick={() => setPath(parentPath(path))}>Back</Button>}
        </div>
      )}
      {list.isPending && <p className="text-fg-muted">Loading…</p>}
      {list.data?.truncated && (
        <Notice tone="info">
          This folder has more entries than the panel lists. Use the terminal or SFTP to see them
          all.
        </Notice>
      )}
      {list.data && entries.length === 0 && (
        <p className="text-sm text-fg-muted">This folder is empty.</p>
      )}
      {entries.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <caption className="sr-only">Files in {here === "" ? "the home" : here}</caption>
            <thead className="text-xs text-fg-muted">
              <tr className="border-b border-line">
                <th scope="col" className="py-2 pr-3 font-medium">
                  Name
                </th>
                <th scope="col" className="py-2 pr-3 font-medium">
                  Size
                </th>
                <th scope="col" className="hidden py-2 pr-3 font-medium sm:table-cell">
                  Modified
                </th>
                <th scope="col" className="hidden py-2 pr-3 font-medium md:table-cell">
                  Permissions
                </th>
                <th scope="col" className="py-2 font-medium">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {entries.map((e) => (
                <EntryRow
                  key={e.name}
                  entry={e}
                  onOpen={() => open(e)}
                  onDownload={() => void download(e)}
                  onAction={(kind) => setAction({ kind, entry: e })}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}

      {action && list.data && (
        <ActionDialog
          projectId={projectId}
          dir={here}
          action={action}
          onClose={() => setAction(undefined)}
          onDone={(created) => {
            setAction(undefined);
            void list.refetch();
            if (created) setEditing({ path: created, size: 0n });
          }}
        />
      )}
    </section>
  );
}

const icons: Record<FileType, ReactNode> = {
  [FileType.UNSPECIFIED]: <File aria-hidden size={16} />,
  [FileType.FILE]: <FileText aria-hidden size={16} />,
  [FileType.DIRECTORY]: <Folder aria-hidden size={16} />,
  [FileType.LINK]: <Link2 aria-hidden size={16} />,
  [FileType.OTHER]: <File aria-hidden size={16} />,
};

const typeNames: Record<FileType, string> = {
  [FileType.UNSPECIFIED]: "",
  [FileType.FILE]: "file",
  [FileType.DIRECTORY]: "folder",
  [FileType.LINK]: "link",
  [FileType.OTHER]: "special file",
};

function EntryRow({
  entry: e,
  onOpen,
  onDownload,
  onAction,
}: {
  entry: FileEntry;
  onOpen: () => void;
  onDownload: () => void;
  onAction: (kind: "rename" | "mode" | "delete") => void;
}) {
  const opens = e.type !== FileType.OTHER;
  return (
    <tr>
      <td className="py-2 pr-3">
        <div className="flex min-w-0 items-center gap-2">
          <span className="shrink-0 text-fg-muted">{icons[e.type]}</span>
          {opens ? (
            <button
              type="button"
              onClick={onOpen}
              aria-label={`${e.name}, ${typeNames[e.type]}`}
              className="rounded text-left break-all text-primary-fg underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-focus"
            >
              {e.name}
            </button>
          ) : (
            <span className="break-all">
              {e.name}
              <span className="sr-only">, {typeNames[e.type]}</span>
            </span>
          )}
          {e.type === FileType.LINK && e.linkTarget && (
            <span className="font-mono text-xs break-all text-fg-muted">→ {e.linkTarget}</span>
          )}
        </div>
      </td>
      <td className="py-2 pr-3 whitespace-nowrap text-fg-muted">
        {e.type === FileType.FILE ? formatBytes(e.size) : ""}
      </td>
      <td className="hidden py-2 pr-3 whitespace-nowrap text-fg-muted sm:table-cell">
        {formatTime(e.modified, "")}
      </td>
      <td className="hidden py-2 pr-3 font-mono text-xs whitespace-nowrap text-fg-muted md:table-cell">
        {e.type === FileType.LINK ? "" : modeString(e.mode)}
      </td>
      <td className="py-1 text-right">
        <Menu
          align="end"
          trigger={
            <Button variant="ghost" aria-label={`Actions for ${e.name}`}>
              <MoreHorizontal aria-hidden size={16} />
            </Button>
          }
        >
          {e.type === FileType.FILE && e.size <= BigInt(maxTransferBytes) && (
            <MenuItem icon={<Download size={14} />} onSelect={onDownload}>
              Download
            </MenuItem>
          )}
          <MenuItem icon={<Pencil size={14} />} onSelect={() => onAction("rename")}>
            Rename or move
          </MenuItem>
          {e.type !== FileType.LINK && (
            <MenuItem icon={<KeyRound size={14} />} onSelect={() => onAction("mode")}>
              Permissions
            </MenuItem>
          )}
          <MenuItem icon={<Trash2 size={14} />} danger onSelect={() => onAction("delete")}>
            Delete
          </MenuItem>
        </Menu>
      </td>
    </tr>
  );
}

/** The dialog of an action in the folder dir. onDone gets the path of a new file. */
function ActionDialog({
  projectId,
  dir,
  action,
  onClose,
  onDone,
}: {
  projectId: string;
  dir: string;
  action: Action;
  onClose: () => void;
  onDone: (created?: string) => void;
}) {
  const transport = useTransport();
  const files = createClient(FileService, transport);
  const entry = "entry" in action ? action.entry : undefined;
  const entryPath = entry ? joinPath(dir, entry.name) : "";
  const [value, setValue] = useState(() => {
    if (action.kind === "rename") return entryPath;
    if (action.kind === "mode" && entry) return modeOctal(entry.mode);
    return "";
  });
  const [fieldError, setFieldError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const folder = entry?.type === FileType.DIRECTORY;
  const what = folder ? "folder" : entry?.type === FileType.LINK ? "link" : "file";
  const where = dir === "" ? "the home" : dir;

  async function submit(event: FormEvent) {
    event.preventDefault();
    let check: string | undefined;
    if (action.kind === "new-file" || action.kind === "new-folder") check = checkFileName(value);
    if (action.kind === "rename") check = checkFilePath(value);
    if (action.kind === "mode" && parseMode(value) === undefined) {
      check = "Enter three octal digits, such as 644 or 755.";
    }
    setFieldError(check);
    setError(undefined);
    if (check) return;
    setBusy(true);
    try {
      switch (action.kind) {
        case "new-file": {
          const p = joinPath(dir, value);
          await files.writeFile({ projectId, path: p, content: new Uint8Array(), create: true });
          onDone(p);
          return;
        }
        case "new-folder":
          await files.makeDirectory({ projectId, path: joinPath(dir, value) });
          break;
        case "rename":
          await files.renameFile({ projectId, from: entryPath, to: cleanPath(value) });
          break;
        case "mode":
          await files.changeFileMode({ projectId, path: entryPath, mode: parseMode(value) ?? 0 });
          break;
        case "delete":
          await files.deleteFile({ projectId, path: entryPath, recursive: folder });
          break;
      }
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  const titles: Record<Action["kind"], string> = {
    "new-file": "New file",
    "new-folder": "New folder",
    rename: `Rename or move ${entry?.name ?? ""}`,
    mode: `Permissions of ${entry?.name ?? ""}`,
    delete: `Delete ${entry?.name ?? ""}?`,
  };
  const submitLabels: Record<Action["kind"], string> = {
    "new-file": "Create file",
    "new-folder": "Create folder",
    rename: "Rename",
    mode: "Change permissions",
    delete: `Delete ${what}`,
  };
  const parsed = action.kind === "mode" ? parseMode(value) : undefined;

  return (
    <Dialog
      title={titles[action.kind]}
      open
      onOpenChange={(o) => {
        if (!o && !busy) onClose();
      }}
    >
      <form onSubmit={(e) => void submit(e)} noValidate className="flex flex-col gap-4">
        {(action.kind === "new-file" || action.kind === "new-folder") && (
          <Field
            label="Name"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            error={fieldError}
            hint={`In ${where}.`}
            autoComplete="off"
            spellCheck={false}
          />
        )}
        {action.kind === "rename" && (
          <Field
            label="New path"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            error={fieldError}
            hint="From the project's home. Change the folders to move it. A file or folder there already is not replaced."
            autoComplete="off"
            spellCheck={false}
          />
        )}
        {action.kind === "mode" && (
          <Field
            label="Permissions"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            error={fieldError}
            inputMode="numeric"
            hint={`In octal, such as 644 for files and 755 for folders. ${
              parsed === undefined ? "" : `That is ${modeString(parsed)}.`
            }`}
            autoComplete="off"
          />
        )}
        {action.kind === "delete" && (
          <p>
            {folder ? (
              <>
                The folder <span className="font-mono break-all">{entryPath}</span> and everything
                in it will be deleted.
              </>
            ) : entry?.type === FileType.LINK ? (
              <>
                The link <span className="font-mono break-all">{entryPath}</span> will be deleted;
                what it points to stays.
              </>
            ) : (
              <>
                <span className="font-mono break-all">{entryPath}</span> will be deleted.
              </>
            )}{" "}
            This cannot be undone.
          </p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-2">
          <DialogClose asChild>
            <Button disabled={busy}>Cancel</Button>
          </DialogClose>
          {action.kind === "delete" ? (
            <Button type="submit" variant="danger" size="md" busy={busy}>
              {submitLabels[action.kind]}
            </Button>
          ) : (
            <PrimaryButton busy={busy}>{submitLabels[action.kind]}</PrimaryButton>
          )}
        </div>
      </form>
    </Dialog>
  );
}

/** A text file, open in the editor. */
function FileEditor({
  projectId,
  path,
  size,
  onClose,
}: {
  projectId: string;
  path: string;
  size: bigint;
  onClose: () => void;
}) {
  const transport = useTransport();
  const tooLarge = size > BigInt(maxEditorBytes);
  // Read once: a new answer would make the editor again and lose what is typed.
  const read = useQuery(
    FileService.method.readFile,
    { projectId, path },
    {
      enabled: !tooLarge,
      gcTime: 0,
      staleTime: Number.POSITIVE_INFINITY,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    },
  );
  const text = useMemo(() => (read.data ? decodeText(read.data.content) : undefined), [read.data]);
  const handle = useRef<CodeEditorHandle>(null);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const [confirmClose, setConfirmClose] = useState(false);
  // Changes since the editor opened: a save clears dirty only if none came
  // while it was on its way.
  const changes = useRef(0);
  const savingRef = useRef(false);

  const onChange = useCallback(() => {
    changes.current++;
    setDirty(true);
    setSaved(false);
  }, []);

  const save = useCallback(async () => {
    const t = handle.current?.text();
    if (t === undefined || savingRef.current) return;
    const content = encodeText(t);
    if (content.length > maxEditorBytes) {
      setSaveError("The text is larger than 2 MiB, the most the editor saves.");
      return;
    }
    const at = changes.current;
    savingRef.current = true;
    setSaving(true);
    setSaveError(undefined);
    try {
      await createClient(FileService, transport).writeFile({ projectId, path, content });
      if (changes.current === at) {
        setDirty(false);
        setSaved(true);
      }
    } catch (e) {
      setSaveError(errorMessage(e));
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  }, [projectId, path, transport]);

  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const name = baseName(path);
  const close = () => (dirty ? setConfirmClose(true) : onClose());
  let body: ReactNode;
  if (tooLarge) {
    body = (
      <Notice tone="info">
        This file has {formatBytes(size)}: the editor opens files of up to 2 MiB. Use the terminal
        or SFTP for it.
      </Notice>
    );
  } else if (read.error) {
    body = <Notice tone="danger">{errorMessage(read.error)}</Notice>;
  } else if (read.isPending) {
    body = <p className="text-fg-muted">Opening the file…</p>;
  } else if (!text) {
    body = (
      <Notice tone="info">
        This file is not UTF-8 text, so the editor does not open it. Use the terminal or SFTP for
        it.
      </Notice>
    );
  } else {
    body = (
      <Suspense fallback={<p className="text-fg-muted">Loading the editor…</p>}>
        <CodeEditor
          initial={text.text}
          lineSeparator={text.lineSeparator}
          language={languageFor(name)}
          label={`Contents of ${name}`}
          onChange={onChange}
          onSave={() => void save()}
          handle={handle}
        />
      </Suspense>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h3 className="font-mono text-sm break-all">{path}</h3>
          {read.data && (
            <p className="text-xs text-fg-muted">
              {modeString(read.data.mode)} · modified {formatTime(read.data.modified, "")}
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <span role="status" className="text-xs text-fg-muted">
            {saving ? "Saving…" : dirty ? "Unsaved changes" : saved ? "Saved" : ""}
          </span>
          {text && (
            <Button
              variant="primary"
              busy={saving}
              disabled={!dirty}
              onClick={() => void save()}
              aria-keyshortcuts="Control+S Meta+S"
            >
              Save
            </Button>
          )}
          <Button onClick={close}>Close</Button>
        </div>
      </div>
      {saveError && <Notice tone="danger">{saveError}</Notice>}
      {body}
      {text && (
        <p className="text-xs text-fg-muted">
          Ctrl-S or ⌘-S saves. A save replaces the file as a whole: if it changed on the server
          since you opened it, those changes are lost.
        </p>
      )}
      <Dialog
        title="Discard your changes?"
        description={`${name} has changes that are not saved.`}
        open={confirmClose}
        onOpenChange={setConfirmClose}
        footer={
          <>
            <DialogClose asChild>
              <Button>Keep editing</Button>
            </DialogClose>
            <Button variant="danger" onClick={onClose}>
              Discard changes
            </Button>
          </>
        }
      />
    </div>
  );
}
