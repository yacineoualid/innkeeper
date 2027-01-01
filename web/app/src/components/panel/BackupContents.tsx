// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Backup,
  type BackupDatabase,
  type BackupFile,
  BackupFileType,
  type BackupMailbox,
  BackupService,
  type CreateBackupDownloadRequestSchema,
  type RestoreItem,
  RestoreItemSchema,
} from "@innkeeper/api";
import {
  Button,
  Checkbox,
  ChoiceGroup,
  Dialog,
  DialogClose,
  Notice,
  PrimaryButton,
} from "@innkeeper/ui";
import {
  ChevronRight,
  Download as DownloadIcon,
  File,
  FileText,
  Folder,
  Link2,
  X,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import {
  describeItem,
  engineNames,
  itemKey,
  messagesText,
  onlyMail,
  overlaps,
} from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { breadcrumbs, joinPath, parentPath, saveLink } from "../../lib/files.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";

type Mode = "beside" | "in-place";

/** The parts of a backup that one can ask for alone, as the last part of the address. */
export const backupParts = ["files", "mail", "databases", "apps"] as const;
export type BackupPart = (typeof backupParts)[number];

const fileItem = (file: string) =>
  create(RestoreItemSchema, { item: { case: "file", value: file } });
const databaseItem = (d: BackupDatabase) =>
  create(RestoreItemSchema, {
    item: { case: "database", value: { engine: d.engine, name: d.name } },
  });
const appItem = (name: string) =>
  create(RestoreItemSchema, { item: { case: "containerApp", value: name } });
const mailItem = (address: string, folder = "") =>
  create(RestoreItemSchema, { item: { case: "mailbox", value: { address, folder } } });

type Part = NonNullable<MessageInitShape<typeof CreateBackupDownloadRequestSchema>["part"]>;
type Download = (part: Part) => void;
/** Nothing for somebody who can only download. */
type Toggle = ((item: RestoreItem) => void) | undefined;

/**
 * What is in a backup, and a choice of it to put back (ADR-0028, decision 7).
 * The project's server reads the backup for it, which takes a second or more.
 */
export function BackupContents({
  backup,
  only,
  canManage,
  onStarted,
}: {
  backup: Backup;
  /** What of it somebody has asked for; all of it if they have not said. */
  only?: BackupPart;
  /** Whether they may put something back, and not only download it. */
  canManage: boolean;
  onStarted: () => void;
}) {
  const transport = useTransport();
  const [chosen, setChosen] = useState<RestoreItem[]>([]);
  const [mode, setMode] = useState<Mode>("beside");
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();

  const keys = new Set(chosen.map(itemKey));
  const change = (item: RestoreItem) => {
    const key = itemKey(item);
    setFailure(undefined);
    setChosen(
      keys.has(key)
        ? chosen.filter((i) => itemKey(i) !== key)
        : [...chosen.filter((i) => !partOf(i, item)), item],
    );
  };
  const toggle = canManage ? change : undefined;
  const whole = keys.has(itemKey(fileItem("")));
  const apps = chosen.some((i) => i.item.case === "containerApp");
  const mail = chosen.some((i) => i.item.case === "mailbox");
  const inPlace = mode === "in-place" && !onlyMail(chosen);

  const [downloadError, setDownloadError] = useState<string>();
  const download: Download = async (part) => {
    setDownloadError(undefined);
    try {
      const link = await createClient(BackupService, transport).createBackupDownload({
        backupId: backup.id,
        part,
      });
      saveLink(link.url);
    } catch (e) {
      setDownloadError(errorMessage(e));
    }
  };

  async function start() {
    setBusy(true);
    setFailure(undefined);
    try {
      await createClient(BackupService, transport).restoreBackup({
        backupId: backup.id,
        items: chosen,
        inPlace,
      });
      onStarted();
    } catch (e) {
      setFailure(errorMessage(e));
      setConfirming(false);
      setBusy(false);
    }
  }

  return (
    <section aria-label="Backup" className="flex flex-col gap-5">
      {downloadError && <Notice tone="danger">{downloadError}</Notice>}
      {(!only || only === "databases") && (
        <Databases
          alone={!!only}
          backup={backup}
          chosen={keys}
          onToggle={toggle}
          onDownload={download}
        />
      )}
      {(!only || only === "apps") && (
        <Apps
          alone={!!only}
          backup={backup}
          chosen={keys}
          onToggle={toggle}
          onDownload={download}
        />
      )}
      {(!only || only === "mail") && (
        <Mail
          alone={!!only}
          backup={backup}
          chosen={keys}
          onToggle={toggle}
          onDownload={download}
        />
      )}
      {(!only || only === "files") && (
        <Files
          alone={!!only}
          backup={backup}
          chosen={chosen}
          onToggle={toggle}
          onDownload={download}
        />
      )}

      {canManage && (
        <div className="flex flex-col gap-4 border-t border-line pt-4">
          {chosen.length === 0 ? (
            <p className="text-sm text-fg-muted">Nothing is chosen yet.</p>
          ) : (
            <ul aria-label="Chosen" className="flex flex-wrap gap-2 text-sm">
              {chosen.map((i) => (
                <li
                  key={itemKey(i)}
                  className="flex items-center gap-1 rounded-md border border-line px-2 py-1"
                >
                  <span className="break-all">{describeItem(i)}</span>
                  <button
                    type="button"
                    aria-label={`Leave out ${describeItem(i)}`}
                    onClick={() => change(i)}
                    className="rounded p-0.5 text-fg-muted hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
                  >
                    <X aria-hidden size={14} />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {mail && (
            <p className="text-sm text-fg-muted">
              Of mail, the messages that a mailbox does not have any more are added to it. Nothing
              that is in it changes.
            </p>
          )}
          {!onlyMail(chosen) && only !== "mail" && (
            <ChoiceGroup<Mode>
              legend="Where to"
              name="restore-mode"
              value={mode}
              onChange={setMode}
              choices={[
                {
                  value: "beside",
                  label: "Beside what is there",
                  hint: "Files and the data of container apps go into a new folder in the project's home, and each database into a new one. Nothing that is there changes.",
                },
                {
                  value: "in-place",
                  label: "In place of what is there",
                  hint: "Files and folders take the place of those that are there, with nothing newer left in them. Databases are emptied and filled again. The present state is backed up first and kept for 7 days, so you can undo it.",
                },
              ]}
            />
          )}
          {inPlace && whole && (
            <Notice tone="warning">
              All of the home cannot go in place. Choose single sites or folders.
            </Notice>
          )}
          {failure && <Notice tone="danger">{failure}</Notice>}
          <div>
            <PrimaryButton
              type="button"
              busy={busy}
              disabled={busy || chosen.length === 0 || (inPlace && whole)}
              onClick={() => (inPlace ? setConfirming(true) : void start())}
            >
              Put back
            </PrimaryButton>
          </div>
        </div>
      )}

      <Dialog
        title="Put it in place of what is there?"
        description={`What was added or changed there since this backup goes. The programs that use it stop answering for a moment, and those that run in these folders are restarted.${apps ? " Container apps whose data comes back are stopped until all of it is there." : ""}`}
        open={confirming}
        onOpenChange={(open) => !busy && setConfirming(open)}
        footer={
          <>
            <DialogClose asChild>
              <Button disabled={busy}>Cancel</Button>
            </DialogClose>
            <Button variant="danger" busy={busy} onClick={() => void start()}>
              Back up and put back
            </Button>
          </>
        }
      >
        <ul className="list-disc pl-5 text-sm">
          {chosen.map((i) => (
            <li key={itemKey(i)} className="break-all">
              {describeItem(i)}
            </li>
          ))}
        </ul>
      </Dialog>
    </section>
  );
}

/** A part of the backup, to choose if it can be put back here. */
function Part({
  label,
  hint,
  checked,
  disabled,
  onToggle,
}: {
  label: string;
  hint: string;
  checked: boolean;
  disabled?: boolean;
  onToggle?: () => void;
}) {
  if (onToggle) {
    return (
      <Checkbox
        label={label}
        hint={hint}
        checked={checked}
        disabled={disabled}
        onChange={onToggle}
      />
    );
  }
  return (
    <div className="min-w-0 text-sm">
      <p className="font-medium break-all">{label}</p>
      <p className="text-fg-muted">{hint}</p>
    </div>
  );
}

/** Downloads a part of the backup; what names it. */
function DownloadButton({
  what,
  onClick,
  children,
}: {
  what: string;
  onClick: () => void;
  children?: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={`Download ${what}`}
      title="Download"
      onClick={onClick}
      className="inline-flex shrink-0 items-center gap-1.5 rounded p-1 text-fg-muted hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
    >
      <DownloadIcon aria-hidden size={16} />
      {children}
    </button>
  );
}

function Databases({
  alone,
  backup,
  chosen,
  onToggle,
  onDownload,
}: {
  /** The page is about nothing else, and says so. */
  alone: boolean;
  backup: Backup;
  chosen: Set<string>;
  onToggle: Toggle;
  onDownload: Download;
}) {
  const { data, error, isPending } = useQuery(
    BackupService.method.listBackupDatabases,
    { backupId: backup.id },
    { staleTime: 60_000 },
  );
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className={alone ? "sr-only" : "mb-2 text-sm font-medium"}>Databases</legend>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-sm text-fg-muted">Reading the backup…</p>}
      {data?.databases.length === 0 && (
        <p className="text-sm text-fg-muted">There are none in this backup.</p>
      )}
      {data?.databases.map((d) => {
        const item = databaseItem(d);
        return (
          <div key={itemKey(item)} className="flex items-start justify-between gap-3">
            <Part
              label={d.name}
              hint={`${engineNames[d.engine] ?? d.engine}, ${formatBytes(d.bytes)}${d.exists || !onToggle ? "" : "; the project no longer has it, so it can only go beside"}`}
              checked={chosen.has(itemKey(item))}
              onToggle={onToggle && (() => onToggle(item))}
            />
            <DownloadButton
              what={`the database ${d.name}`}
              onClick={() =>
                onDownload({ case: "database", value: { engine: d.engine, name: d.name } })
              }
            />
          </div>
        );
      })}
    </fieldset>
  );
}

/** The container apps whose volumes are in the backup; nothing without any. */
function Apps({
  alone,
  backup,
  chosen,
  onToggle,
  onDownload,
}: {
  /** The page is about nothing else, and says so. */
  alone: boolean;
  backup: Backup;
  chosen: Set<string>;
  onToggle: Toggle;
  onDownload: Download;
}) {
  const { data, error } = useQuery(
    BackupService.method.listBackupContainerApps,
    { backupId: backup.id },
    { staleTime: 60_000 },
  );
  if (!error && !data?.apps.length) return null;
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className={alone ? "sr-only" : "mb-2 text-sm font-medium"}>
        Data of container apps
      </legend>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data?.apps.map((a) => {
        const item = appItem(a.name);
        return (
          <div key={a.name} className="flex flex-wrap items-start justify-between gap-3">
            <Part
              label={a.name}
              hint={
                a.exists || !onToggle
                  ? "All of its volumes, which fit together"
                  : "The project no longer has it, so its data can only go beside"
              }
              checked={chosen.has(itemKey(item))}
              onToggle={onToggle && (() => onToggle(item))}
            />
            <ul aria-label={`Volumes of ${a.name}`} className="flex flex-col gap-1 text-sm">
              {a.volumes.map((v) => (
                <li key={v.name} className="flex items-center justify-end gap-2">
                  <span className="break-all">{v.name}</span>
                  <span className="whitespace-nowrap text-fg-muted">{formatBytes(v.bytes)}</span>
                  <DownloadButton
                    what={`the volume ${v.name} of ${a.name}`}
                    onClick={() =>
                      onDownload({ case: "volume", value: { containerApp: a.name, name: v.name } })
                    }
                  />
                </li>
              ))}
            </ul>
          </div>
        );
      })}
    </fieldset>
  );
}

/** Whether an item is a folder of the mailbox that another one is all of. */
function partOf(i: RestoreItem, all: RestoreItem): boolean {
  return (
    i.item.case === "mailbox" &&
    all.item.case === "mailbox" &&
    all.item.value.folder === "" &&
    i.item.value.address === all.item.value.address
  );
}

/** The mailboxes in the backup, with their folders; nothing without any. */
function Mail({
  alone,
  backup,
  chosen,
  onToggle,
  onDownload,
}: {
  /** The page is about nothing else, and says so. */
  alone: boolean;
  backup: Backup;
  chosen: Set<string>;
  onToggle: Toggle;
  onDownload: Download;
}) {
  const { data, error } = useQuery(
    BackupService.method.listBackupMailboxes,
    { backupId: backup.id },
    { staleTime: 60_000 },
  );
  if (!error && !data?.mailboxes.length) return null;
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className={alone ? "sr-only" : "mb-2 text-sm font-medium"}>Mail</legend>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data?.mailboxes.map((m) => (
        <MailboxChoice
          key={m.address}
          mailbox={m}
          chosen={chosen}
          onToggle={onToggle}
          onDownload={onDownload}
        />
      ))}
    </fieldset>
  );
}

function MailboxChoice({
  mailbox: m,
  chosen,
  onToggle,
  onDownload,
}: {
  mailbox: BackupMailbox;
  chosen: Set<string>;
  onToggle: Toggle;
  onDownload: Download;
}) {
  const [open, setOpen] = useState(false);
  const all = mailItem(m.address);
  const whole = chosen.has(itemKey(all));
  const size = `${messagesText(m.messages)}, ${formatBytes(m.bytes)}`;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-start justify-between gap-3">
        <Part
          label={m.address}
          hint={
            m.exists || !onToggle
              ? size
              : `${size}; to put it back, add this mailbox under Email first`
          }
          checked={whole}
          disabled={!m.exists}
          onToggle={onToggle && (() => onToggle(all))}
        />
        <div className="flex items-center gap-2">
          {m.folders.length > 1 && (
            <Button
              size="sm"
              aria-expanded={open}
              aria-label={`Folders of ${m.address}`}
              onClick={() => setOpen(!open)}
            >
              Folders
            </Button>
          )}
          <DownloadButton
            what={`the mailbox ${m.address}`}
            onClick={() => onDownload({ case: "mailbox", value: m.address })}
          />
        </div>
      </div>
      {open && (
        <ul aria-label={`Folders of ${m.address}`} className="flex flex-col gap-2 pl-7">
          {m.folders.map((f) => {
            const item = mailItem(m.address, f.name);
            return (
              <li key={f.name}>
                <Part
                  label={f.name}
                  hint={`${messagesText(f.messages)}, ${formatBytes(f.bytes)}`}
                  checked={whole || chosen.has(itemKey(item))}
                  // The whole mailbox brings all of its folders.
                  disabled={!m.exists || whole}
                  onToggle={onToggle && (() => onToggle(item))}
                />
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

const icons: Record<BackupFileType, ReactNode> = {
  [BackupFileType.UNSPECIFIED]: <File aria-hidden size={16} />,
  [BackupFileType.FILE]: <FileText aria-hidden size={16} />,
  [BackupFileType.FOLDER]: <Folder aria-hidden size={16} />,
  [BackupFileType.LINK]: <Link2 aria-hidden size={16} />,
  [BackupFileType.OTHER]: <File aria-hidden size={16} />,
};

const typeNotes: Record<BackupFileType, string> = {
  [BackupFileType.UNSPECIFIED]: "",
  [BackupFileType.FILE]: "",
  [BackupFileType.FOLDER]: "",
  [BackupFileType.LINK]: "a link: it comes back with its folder",
  [BackupFileType.OTHER]: "a special file: it is not put back",
};

function Files({
  alone,
  backup,
  chosen,
  onToggle,
  onDownload,
}: {
  /** The page is about nothing else, and says so. */
  alone: boolean;
  backup: Backup;
  chosen: RestoreItem[];
  onToggle: Toggle;
  onDownload: Download;
}) {
  const [path, setPath] = useState("");
  const { data, error, isPending } = useQuery(
    BackupService.method.listBackupFiles,
    { backupId: backup.id, path },
    { staleTime: 60_000 },
  );
  const box = (file: string, label: string) => {
    if (!onToggle) return null;
    const item = fileItem(file);
    const checked = chosen.some((i) => itemKey(i) === itemKey(item));
    return (
      <input
        type="checkbox"
        aria-label={label}
        className="size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-60"
        checked={checked || chosen.some((i) => covers(i, file))}
        // A folder that is chosen brings what is in it.
        disabled={!checked && chosen.some((i) => overlaps(i, file))}
        onChange={() => onToggle(item)}
      />
    );
  };
  return (
    <section aria-label="Files in the backup" className="flex flex-col gap-3">
      {!alone && <h2 className="text-sm font-medium">Files</h2>}
      <nav aria-label="Folder in the backup">
        <ol className="flex flex-wrap items-center gap-1 text-sm">
          {breadcrumbs(path).map((c, i, all) => (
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
      {error && (
        <div className="flex flex-col items-start gap-2">
          <Notice tone="danger">{errorMessage(error)}</Notice>
          {path !== "" && <Button onClick={() => setPath(parentPath(path))}>Back</Button>}
        </div>
      )}
      {isPending && <p className="text-sm text-fg-muted">Reading the backup…</p>}
      {data?.truncated && (
        <Notice tone="info">
          This folder has more entries than the panel lists. Choose the folder itself to
          {onToggle ? " put all of it back" : " download all of it"}.
        </Notice>
      )}
      {data && data.files.length === 0 && (
        <p className="text-sm text-fg-muted">This folder is empty.</p>
      )}
      {data && data.files.length > 0 && (
        <ul
          aria-label={path === "" ? "Files in the home" : `Files in ${path}`}
          className="max-h-96 divide-y divide-line overflow-y-auto rounded-md border border-line"
        >
          <li className="flex items-center gap-3 px-3 py-2 text-sm">
            {box(path, path === "" ? "Choose all of the home" : `Choose all of ${path}`)}
            <span className="flex-1">{path === "" ? "All of the home" : "All of this folder"}</span>
            <DownloadButton
              what={path === "" ? "all of the home" : `all of ${path}`}
              onClick={() => onDownload({ case: "file", value: path })}
            />
          </li>
          {data.files.map((f) => (
            <Row
              key={f.name}
              file={f}
              choose={box(joinPath(path, f.name), `Choose ${f.name}`)}
              onOpen={() => setPath(joinPath(path, f.name))}
              onDownload={() => onDownload({ case: "file", value: joinPath(path, f.name) })}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

/** Whether a choice brings a file because it is in a folder of it. */
function covers(i: RestoreItem, file: string): boolean {
  return (
    i.item.case === "file" &&
    i.item.value !== file &&
    (i.item.value === "" || file.startsWith(`${i.item.value}/`))
  );
}

function Row({
  file: f,
  choose,
  onOpen,
  onDownload,
}: {
  file: BackupFile;
  /** Null if nothing can be chosen here. */
  choose: ReactNode;
  onOpen: () => void;
  onDownload: () => void;
}) {
  const goes = f.type === BackupFileType.FILE || f.type === BackupFileType.FOLDER;
  return (
    <li className="flex items-center gap-3 px-3 py-2 text-sm">
      {goes || !choose ? choose : <span className="size-4 shrink-0" />}{" "}
      <span className="shrink-0 text-fg-muted">{icons[f.type]}</span>{" "}
      <span className="min-w-0 flex-1">
        {f.type === BackupFileType.FOLDER ? (
          <button
            type="button"
            onClick={onOpen}
            aria-label={`${f.name}, folder`}
            className="rounded text-left break-all text-primary-fg underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-focus"
          >
            {f.name}
          </button>
        ) : (
          <span className="break-all">{f.name}</span>
        )}
        {typeNotes[f.type] && (
          <span className="block text-xs text-fg-muted">{typeNotes[f.type]}</span>
        )}
      </span>{" "}
      <span className="shrink-0 whitespace-nowrap text-fg-muted">
        {f.type === BackupFileType.FILE ? formatBytes(f.size) : ""}
      </span>{" "}
      <span className="hidden shrink-0 whitespace-nowrap text-fg-muted sm:inline">
        {formatTime(f.modifiedAt, "")}
      </span>{" "}
      {goes ? (
        <DownloadButton what={f.name} onClick={onDownload} />
      ) : (
        <span className="w-6 shrink-0" />
      )}
    </li>
  );
}
