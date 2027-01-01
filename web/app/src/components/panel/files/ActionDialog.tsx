// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type FileEntry, FileService, FileType } from "@innkeeper/api";
import { Button, Dialog, DialogClose, Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import {
  checkFileName,
  checkFilePath,
  cleanPath,
  joinPath,
  modeOctal,
  modeString,
  parseMode,
} from "../../../lib/files.ts";

/** What a dialog of the browser does. */
export type Action =
  | { kind: "new-file" }
  | { kind: "new-folder" }
  | { kind: "rename"; entry: FileEntry }
  | { kind: "mode"; entry: FileEntry }
  | { kind: "delete"; entry: FileEntry };

/** The dialog of an action in the folder dir. onDone gets the path that is there now, if one is. */
export function ActionDialog({
  projectId,
  dir,
  action,
  kept,
  onClose,
  onDone,
}: {
  projectId: string;
  dir: string;
  action: Action;
  /** Whether a backup has it, for what is to be deleted. */
  kept?: string;
  onClose: () => void;
  onDone: (now?: string) => void;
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
          onDone(cleanPath(value));
          return;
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
            {kept?.startsWith("The copy")
              ? `${kept}, and you can bring it back from there.`
              : folder
                ? "What is in it can come back from a backup, as it was then."
                : "This cannot be undone."}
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
