// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BackupService,
  type FileEntry,
  FileService,
  FileType,
  type ListFilesResponse,
  SiteService,
} from "@innkeeper/api";
import { Aside, Button, cx, Notice } from "@innkeeper/ui";
import {
  ChevronRight,
  CodeXml,
  File as FileIcon,
  FileText,
  Folder,
  Image,
  Link2,
  RefreshCw,
  Search,
  Upload,
} from "lucide-react";
import { type DragEvent, type ReactNode, useCallback, useRef, useState } from "react";
import { useDebounced } from "../../../lib/debounce.ts";
import { errorMessage } from "../../../lib/errors.ts";
import {
  baseName,
  joinPath,
  languageFor,
  parentPath,
  pictureType,
  saveLink,
} from "../../../lib/files.ts";
import { type Place, placeOf, placesOf, stepsTo, useFilesAt } from "../../../lib/filesAt.ts";
import { formatTime } from "../../../lib/format.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { chosen, dropped } from "../../../lib/ownfiles.ts";
import { useWide } from "../../../lib/wide.ts";
import type { Brought } from "../../../lib/zip.ts";
import { UploadList, useUploads } from "../Uploads.tsx";
import { type Action, ActionDialog } from "./ActionDialog.tsx";
import { FileEditor } from "./FileEditor.tsx";
import { keptBy, OneFile } from "./OneFile.tsx";

/** What comes to the head of the page from here. */
export interface HeadActions {
  onUpload: () => void;
  onNew: (kind: "new-file" | "new-folder") => void;
}

/** From how many files on a program is the better way: each of them is a request of its own. */
const mostAtOnce = 1_000;

/**
 * The files of a project, as its user on its server, in its cage (ADR-0024, decision 6; ADR-0082). They are there at
 * once, in the folder of the first site. One of them shows at the side of the list, on a phone as a page of its own.
 */
export function FileBrowser({
  projectId,
  head,
}: {
  projectId: string;
  /** Draws the head of the page, with what one can do here. */
  head: (actions?: HeadActions) => ReactNode;
}) {
  const sites = useQuery(SiteService.method.listSites, { projectId }, { retry: false });
  const [at, go] = useFilesAt();
  if (!at && sites.isPending) {
    return (
      <>
        {head()}
        <p className="text-fg-muted">Loading…</p>
      </>
    );
  }
  const places = placesOf(sites.data?.sites ?? []);
  return (
    <Browser
      projectId={projectId}
      places={places}
      // An app has no folder that visitors see.
      at={at ?? { folder: places[0]?.opens ?? "" }}
      first={!at}
      go={go}
      head={head}
    />
  );
}

function Browser({
  projectId,
  places,
  at,
  first,
  go,
  head,
}: {
  projectId: string;
  places: Place[];
  at: NonNullable<ReturnType<typeof useFilesAt>[0]>;
  /** Nobody has gone anywhere yet. */
  first: boolean;
  go: ReturnType<typeof useFilesAt>[1];
  head: (actions?: HeadActions) => ReactNode;
}) {
  const transport = useTransport();
  const client = createClient(FileService, transport);
  const backups =
    useQuery(
      BackupService.method.listBackups,
      { accountId: projectId },
      { retry: false, staleTime: 60_000 },
    ).data?.backups ?? [];
  const wide = useWide();
  const { folder } = at;
  const asked = useQuery(FileService.method.listFiles, { projectId, path: folder });
  // The first site can have no such folder, such as one that an app answers: then it begins with all of them.
  const nowhere = first && !!asked.error && folder !== "";
  const home = useQuery(
    FileService.method.listFiles,
    { projectId, path: "" },
    { enabled: nowhere },
  );
  const list = nowhere ? home : asked;
  const here = nowhere ? "" : folder;
  const { refetch } = list;
  const uploads = useUploads(
    projectId,
    useCallback(() => void refetch(), [refetch]),
  );
  const [action, setAction] = useState<{ what: Action; dir: string }>();
  const [typed, setTyped] = useState("");
  const [dragging, setDragging] = useState(false);
  const [bringing, setBringing] = useState(false);
  const [error, setError] = useState<string>();
  const files = useRef<HTMLInputElement>(null);
  const whole = useRef<HTMLInputElement>(null);
  const place = placeOf(places, here);
  const steps = stepsTo(here, place);
  const entries = list.data?.entries ?? [];
  const one = at.file ? entries.find((e) => e.name === at.file) : undefined;
  // What is known of the open folder itself stands in the one that it is in.
  const above = useQuery(
    FileService.method.listFiles,
    { projectId, path: parentPath(here) },
    { enabled: here !== "", retry: false },
  );
  const self = above.data?.entries.find((e) => e.name === baseName(here));
  const open = (path: string) => {
    setTyped("");
    setError(undefined);
    go({ folder: path });
  };

  // A browser saves a file only from a navigation: a link the panel asked for, which works once (ADR-0024, decision 6).
  const download = async (path: string, isFolder = false) => {
    setError(undefined);
    try {
      const d = await client.createDownload({ projectId, path, folder: isFolder });
      saveLink(d.url, isFolder ? "" : baseName(path));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  /** Uploads files, and makes the folders that they come in. */
  async function bring(brought: Brought[]) {
    if (brought.length === 0) return;
    setError(undefined);
    if (brought.length > mostAtOnce) {
      setError(
        `There are more than ${mostAtOnce.toLocaleString("en")} files in it. Bring it with a program, over SFTP or FTP: that is quicker.`,
      );
      return;
    }
    const folders = new Set<string>();
    for (const { path } of brought) {
      for (let dir = parentPath(path); dir !== ""; dir = parentPath(dir)) folders.add(dir);
    }
    const has = new Map([["", new Set(entries.map((e) => e.name))]]);
    setBringing(folders.size > 0);
    try {
      // Those above come first.
      for (const dir of [...folders].sort((a, b) => a.length - b.length)) {
        const path = joinPath(here, dir);
        try {
          await client.makeDirectory({ projectId, path });
        } catch (e) {
          // It may be there already. What it has asks before it is replaced.
          const there = await client.listFiles({ projectId, path }).catch(() => undefined);
          if (!there) throw e;
          has.set(dir, new Set(there.entries.map((x) => x.name)));
        }
      }
      uploads.add(
        brought.map(({ path, file }) => ({
          file,
          dir: joinPath(here, parentPath(path)).replace(/\/$/, ""),
          taken: has.get(parentPath(path))?.has(baseName(path)) ?? false,
        })),
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBringing(false);
      void refetch();
    }
  }
  const pick = (all: FileList | null) => {
    const own = chosen(all ?? []);
    // A ZIP file is one file among others here.
    void bring("zip" in own ? [{ path: own.zip.name, file: own.zip }] : own.files);
  };
  const drop = async (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    const own = await dropped(e.dataTransfer);
    await bring("zip" in own ? [{ path: own.zip.name, file: own.zip }] : own.files);
  };

  if (at.edit && at.file) {
    const path = joinPath(here, at.file);
    return (
      <>
        {head()}
        <FileEditor
          key={path}
          projectId={projectId}
          path={path}
          size={one?.size ?? 0n}
          onClose={() => {
            go({ folder: here, file: at.file });
            void refetch();
          }}
        />
      </>
    );
  }

  const side = one ? (
    <OneFile
      key={one.name}
      projectId={projectId}
      path={joinPath(here, one.name)}
      entry={one}
      titled={wide}
      onEdit={() => go({ folder: here, file: one.name, edit: true })}
      onDownload={(isFolder) => void download(joinPath(here, one.name), isFolder)}
      onAction={(kind) => setAction({ what: { kind, entry: one }, dir: here })}
    />
  ) : undefined;
  const ready = !!list.data;
  return (
    // Dropping files is the mouse's way to upload; Upload is the keyboard's.
    <section
      aria-label="File manager"
      className={cx(
        "flex flex-col gap-6 rounded-lg",
        dragging && "outline-2 outline-offset-8 outline-focus outline-dashed",
      )}
      onDragOver={(e) => {
        if (!ready || !e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={(e) => void drop(e)}
    >
      {head(
        ready
          ? {
              onUpload: () => files.current?.click(),
              onNew: (kind) => setAction({ what: { kind }, dir: here }),
            }
          : undefined,
      )}
      <input
        ref={files}
        type="file"
        multiple
        hidden
        aria-label="Files to upload"
        onChange={(e) => {
          pick(e.target.files);
          e.target.value = "";
        }}
      />
      <input
        ref={whole}
        type="file"
        hidden
        aria-label="A folder to upload"
        // React knows no such property.
        {...{ webkitdirectory: "" }}
        onChange={(e) => {
          pick(e.target.files);
          e.target.value = "";
        }}
      />
      <UploadList uploads={uploads} />
      {bringing && <p role="status">Making its folders…</p>}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap items-start gap-4.5">
        {places.length > 0 && <Places places={places} place={place} here={here} onOpen={open} />}
        <div className="min-w-0 flex-[2_1_24rem] overflow-hidden rounded-xl border border-line bg-surface">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-line px-3 py-2.5">
            <Steps steps={steps} onOpen={open} />
            <div className="flex min-w-0 flex-[1_1_11rem] items-center gap-1 sm:max-w-64">
              <SearchField
                label={`Find a file in ${steps.at(-1)?.label}`}
                value={typed}
                onChange={setTyped}
              />
              <Button
                variant="ghost"
                aria-label="Look again"
                busy={list.isFetching}
                onClick={() => void refetch()}
              >
                {!list.isFetching && <RefreshCw aria-hidden size={16} />}
              </Button>
            </div>
          </div>
          {list.error && (
            <div className="flex flex-col items-start gap-2 p-4">
              <Notice tone="danger">{errorMessage(list.error)}</Notice>
              {here !== "" && <Button onClick={() => open(parentPath(here))}>Back</Button>}
            </div>
          )}
          {list.isPending && <p className="p-4 text-fg-muted">Loading…</p>}
          {typed.trim() ? (
            <Found
              projectId={projectId}
              folder={here}
              typed={typed.trim()}
              onOpen={(path, isFolder) => {
                if (isFolder) return open(path);
                setTyped("");
                go({ folder: parentPath(path), file: baseName(path) });
              }}
            />
          ) : (
            list.data && (
              <Entries
                here={here}
                list={list.data}
                chosen={one?.name}
                onOpen={(e) => open(joinPath(here, e.name))}
                onChoose={(e) => go({ folder: here, file: e.name })}
              />
            )
          )}
          {ready && !typed.trim() && (
            <p className="flex flex-wrap items-center justify-center gap-x-2.5 border-t border-line px-4 py-4 text-sm text-fg-muted">
              <Upload aria-hidden size={18} />
              {dragging ? (
                <span className="font-medium text-primary-fg">Let go, and they come here</span>
              ) : (
                <>
                  Drop files or a whole folder here, or{" "}
                  <button
                    type="button"
                    className="rounded-sm font-medium text-primary-fg underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-focus"
                    onClick={() => whole.current?.click()}
                  >
                    choose a folder
                  </button>
                </>
              )}
            </p>
          )}
        </div>
        {wide && ready && !typed.trim() && (
          <section
            aria-label={one ? one.name : "This folder"}
            className="flex min-w-0 flex-[1_1_18rem] flex-col gap-4 rounded-xl border border-line bg-surface p-5"
          >
            {side ??
              (self ? (
                <OneFile
                  key={here}
                  projectId={projectId}
                  path={here}
                  entry={self}
                  titled
                  says={contentsOf(entries)}
                  onEdit={() => undefined}
                  onDownload={() => void download(here, true)}
                  onAction={(kind) =>
                    setAction({ what: { kind, entry: self }, dir: parentPath(here) })
                  }
                />
              ) : (
                <div>
                  <h2 className="text-lg font-semibold">{steps.at(-1)?.label}</h2>
                  <p className="text-sm text-fg-muted">{contentsOf(entries)}.</p>
                </div>
              ))}
          </section>
        )}
      </div>
      {!wide && one && (
        <Aside open title={one.name} onClose={() => go({ folder: here })}>
          {side}
        </Aside>
      )}
      {action && list.data && (
        <ActionDialog
          projectId={projectId}
          dir={action.dir}
          action={action.what}
          kept={"entry" in action.what ? keptBy(backups, action.what.entry) : undefined}
          onClose={() => setAction(undefined)}
          onDone={(now) => {
            const { kind } = action.what;
            const itself = action.dir !== here;
            setAction(undefined);
            void refetch();
            void above.refetch();
            if (kind === "new-file" && now) go({ folder: here, file: baseName(now), edit: true });
            if (kind === "delete") go({ folder: itself ? action.dir : here });
            // One that has moved elsewhere is found there.
            if (kind === "rename" && now) {
              go(itself ? { folder: now } : { folder: parentPath(now), file: baseName(now) });
            }
          }}
        />
      )}
    </section>
  );
}

/** The folders that people look for: those of the sites, and all of them. */
function Places({
  places,
  place,
  here,
  onOpen,
}: {
  places: Place[];
  place?: Place;
  here: string;
  onOpen: (path: string) => void;
}) {
  const all = [...places, { name: "All files", root: "", opens: "" }];
  return (
    <nav aria-label="Places" className="flex-[0_1_11rem] max-lg:w-full max-lg:flex-none">
      <ul className="flex flex-col gap-0.5 max-lg:flex-row max-lg:overflow-x-auto">
        {all.map((p) => {
          const on = place ? p.root === place.root : p.root === "";
          return (
            <li key={p.root} className="shrink-0">
              <button
                type="button"
                aria-current={on ? "location" : undefined}
                onClick={() => (p.opens !== here || !on) && onOpen(p.opens)}
                className={cx(
                  "flex min-h-10.5 w-full items-center gap-2.5 rounded-md px-3 py-2 text-start text-sm focus-visible:outline-2 focus-visible:outline-focus",
                  on ? "bg-track font-semibold" : "font-medium hover:bg-track",
                )}
              >
                <Folder aria-hidden size={18} className="shrink-0 text-fg-muted" />
                <span className="min-w-0 [overflow-wrap:anywhere]">{p.name}</span>
              </button>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

/** The way to the open folder. */
function Steps({
  steps,
  onOpen,
}: {
  steps: { label: string; path: string }[];
  onOpen: (path: string) => void;
}) {
  return (
    <nav aria-label="Folder" className="min-w-0">
      <ol className="flex flex-wrap items-center text-sm">
        {steps.map((c, i) => (
          <li key={c.path} className="flex items-center">
            {i > 0 && <ChevronRight aria-hidden size={14} className="text-fg-muted" />}
            {i === steps.length - 1 ? (
              <span aria-current="location" className="px-2 py-1.5 font-semibold break-all">
                {c.label}
              </span>
            ) : (
              <button
                type="button"
                onClick={() => onOpen(c.path)}
                className="rounded-md px-2 py-1.5 break-all text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
              >
                {c.label}
              </button>
            )}
          </li>
        ))}
      </ol>
    </nav>
  );
}

function SearchField({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <span className="relative min-w-0 flex-1">
      <Search
        aria-hidden
        size={17}
        className="pointer-events-none absolute start-3 top-1/2 -translate-y-1/2 text-fg-muted"
      />
      <input
        type="search"
        aria-label={label}
        placeholder="Find a file"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        className="min-h-10 w-full rounded-md border border-line-strong bg-canvas ps-9 pe-2 text-sm placeholder:text-fg-muted focus-visible:outline-2 focus-visible:outline-focus"
      />
    </span>
  );
}

/** What a file is, as a small picture. */
function Kind({ entry: e }: { entry: Pick<FileEntry, "name" | "type"> }) {
  const look = { "aria-hidden": true, size: 19, className: "shrink-0" } as const;
  if (e.type === FileType.DIRECTORY)
    return <Folder {...look} className="shrink-0 text-primary-fg" />;
  if (e.type === FileType.LINK) return <Link2 {...look} />;
  if (e.type !== FileType.FILE) return <FileIcon {...look} />;
  if (pictureType(e.name)) return <Image {...look} />;
  return languageFor(e.name) ? <CodeXml {...look} /> : <FileText {...look} />;
}

const typeNames: Record<FileType, string> = {
  [FileType.UNSPECIFIED]: "",
  [FileType.FILE]: "file",
  [FileType.DIRECTORY]: "folder",
  [FileType.LINK]: "link",
  [FileType.OTHER]: "special file",
};

/** The class of a button that is all of its line. */
const wholeLine =
  "text-start [overflow-wrap:anywhere] after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus";

function Entries({
  here,
  list,
  chosen: name,
  onOpen,
  onChoose,
}: {
  here: string;
  list: ListFilesResponse;
  chosen?: string;
  onOpen: (e: FileEntry) => void;
  onChoose: (e: FileEntry) => void;
}) {
  return (
    <>
      {list.truncated && (
        <div className="p-4">
          <Notice tone="info">
            This folder has more in it than is listed here. Look for a file by its name, or use the
            command line.
          </Notice>
        </div>
      )}
      {list.entries.length === 0 ? (
        <p className="p-5 text-sm text-fg-muted">There is nothing in this folder yet.</p>
      ) : (
        <table className="w-full text-start text-sm">
          <caption className="sr-only">Files in {here === "" ? "the home" : here}</caption>
          <thead className="sr-only">
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Changed</th>
              <th scope="col">Size</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {list.entries.map((e) => {
              const folder = e.type === FileType.DIRECTORY;
              const on = e.name === name;
              return (
                <tr
                  key={e.name}
                  className={cx("relative", on ? "bg-primary-soft" : "hover:bg-track/50")}
                >
                  <td className="py-3 ps-4 pe-3">
                    <span className="flex min-w-0 items-center gap-3.5 text-fg-muted">
                      <Kind entry={e} />
                      <span className="min-w-0">
                        <button
                          type="button"
                          aria-label={`${e.name}, ${typeNames[e.type]}`}
                          aria-pressed={folder ? undefined : on}
                          onClick={() => (folder ? onOpen(e) : onChoose(e))}
                          className={cx(wholeLine, "text-fg", (folder || on) && "font-semibold")}
                        >
                          {e.name}
                        </button>
                        {e.type === FileType.LINK && e.linkTarget && (
                          <span className="block font-mono text-xs [overflow-wrap:anywhere]">
                            → {e.linkTarget}
                          </span>
                        )}
                      </span>
                    </span>
                  </td>
                  <td className="px-3 py-3 text-end whitespace-nowrap text-fg-muted max-sm:hidden">
                    {formatTime(e.modified, "")}
                  </td>
                  <td className="w-20 py-3 ps-2 pe-4 text-end whitespace-nowrap text-fg-muted tabular-nums">
                    {e.type === FileType.FILE ? formatBytes(e.size) : ""}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </>
  );
}

/** How long somebody has to stop typing before the server looks. */
const pause = 400;

/** The files with a name, wherever they are below a folder. The project itself looks for them, in its cage. */
function Found({
  projectId,
  folder,
  typed,
  onOpen,
}: {
  projectId: string;
  folder: string;
  typed: string;
  onOpen: (path: string, isFolder: boolean) => void;
}) {
  const name = useDebounced(typed, pause);
  const { data, error, isFetching } = useQuery(
    FileService.method.findFiles,
    { projectId, path: folder, name },
    { enabled: name !== "", retry: false, staleTime: 10_000, refetchOnWindowFocus: false },
  );
  const looks = isFetching || name !== typed;
  const files = data?.files ?? [];
  return (
    <div className="flex flex-col">
      <p role="status" className="px-4 py-3 text-sm text-fg-muted">
        {looks
          ? "We look…"
          : data
            ? files.length === 0
              ? `Nothing below ${folder === "" ? "the home" : baseName(folder)} is called so.`
              : data.more
                ? `The first ${files.length}. There are more: type more of the name.`
                : files.length === 1
                  ? "One is called so."
                  : `${files.length} are called so.`
            : ""}
      </p>
      {error && !looks && (
        <div className="px-4 pb-4">
          <Notice tone="danger">{errorMessage(error)}</Notice>
        </div>
      )}
      {files.length > 0 && (
        <ul aria-label="Found files" className="divide-y divide-line border-t border-line text-sm">
          {files.map(
            ({ path, entry: e }) =>
              e && (
                <li
                  key={path}
                  className="relative flex items-center gap-3.5 px-4 py-2.5 text-fg-muted hover:bg-track/50"
                >
                  <Kind entry={e} />
                  <span className="min-w-0 flex-1">
                    <button
                      type="button"
                      onClick={() => onOpen(path, e.type === FileType.DIRECTORY)}
                      className={cx(wholeLine, "font-medium text-fg")}
                    >
                      {e.name}
                    </button>
                    <span className="block text-xs [overflow-wrap:anywhere]">
                      {parentPath(path) || "the home"}
                    </span>
                  </span>
                  <span className="shrink-0 tabular-nums">
                    {e.type === FileType.FILE ? formatBytes(e.size) : ""}
                  </span>
                </li>
              ),
          )}
        </ul>
      )}
    </div>
  );
}

/** What is in a folder, such as "3 folders and 6 files, of 340 KiB". */
function contentsOf(all: FileEntry[]): string {
  const folders = all.filter((e) => e.type === FileType.DIRECTORY).length;
  const files = all.length - folders;
  const size = all.reduce((sum, e) => sum + (e.type === FileType.FILE ? e.size : 0n), 0n);
  const count = (n: number, one: string, more: string) =>
    n === 0 ? "" : n === 1 ? `1 ${one}` : `${n.toLocaleString("en")} ${more}`;
  if (all.length === 0) return "Nothing is in it";
  return `${[count(folders, "folder", "folders"), count(files, "file", "files")].filter(Boolean).join(" and ")}${files > 0 ? `, of ${formatBytes(size)}` : ""}`;
}
