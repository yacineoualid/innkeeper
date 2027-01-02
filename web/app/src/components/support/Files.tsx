// SPDX-License-Identifier: AGPL-3.0-only

import { base64Encode } from "@bufbuild/protobuf/wire";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type TicketFile, TicketFileService, TicketFileState } from "@innkeeper/api";
import { Button, Notice, TextArea } from "@innkeeper/ui";
import { type ClipboardEvent, type ComponentProps, type ReactNode, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { saveFile } from "../../lib/saveFile.ts";

/** How much of a file goes in one message: more is too large for the API, as it travels as text. */
const aPart = 2 << 20;
const mostFiles = 10;

/** Files that somebody adds to what they write. They are on the server at once, and sent with the text. */
export function useAddedFiles() {
  const transport = useTransport();
  const [files, setFiles] = useState<TicketFile[]>([]);
  const [coming, setComing] = useState<{ name: string; percent: number }>();
  const [errors, setErrors] = useState<string[]>([]);

  async function add(all: File[]) {
    const client = createClient(TicketFileService, transport);
    const wrong: string[] = [];
    let room = mostFiles - files.length;
    for (const file of all) {
      if (room-- <= 0) {
        wrong.push("Ten files with a message are the most.");
        break;
      }
      try {
        setComing({ name: file.name, percent: 0 });
        let id = "";
        for (let at = 0; ; ) {
          const content = new Uint8Array(await file.slice(at, at + aPart).arrayBuffer());
          at += content.length;
          const res = await client.addTicketFile(
            id ? { id, content } : { name: file.name, size: BigInt(file.size), content },
          );
          id = res.file?.id ?? "";
          if (res.complete && res.file) {
            const added = res.file;
            setFiles((now) => [...now, added]);
            break;
          }
          setComing({ name: file.name, percent: Math.round((at / file.size) * 100) });
        }
      } catch (e) {
        wrong.push(errorMessage(e));
      }
    }
    setErrors(wrong);
    setComing(undefined);
  }
  return {
    files,
    ids: files.map((f) => f.id),
    coming,
    errors,
    add,
    remove: (id: string) => {
      setFiles((now) => now.filter((f) => f.id !== id));
      // If that fails, it is deleted after a day.
      createClient(TicketFileService, transport)
        .removeTicketFile({ id })
        .catch(() => undefined);
    },
    clear: () => {
      setFiles([]);
      setErrors([]);
    },
    /** For a field of text: a picture from the clipboard is added as a file. */
    paste: (e: ClipboardEvent) => {
      const pictures = [...e.clipboardData.files];
      if (pictures.length === 0) return;
      e.preventDefault();
      void add(pictures);
    },
  };
}

type Added = ReturnType<typeof useAddedFiles>;

/** Adds files to a text, and shows those that were added. */
export function AddFiles({ added }: { added: Added }) {
  return (
    <div className="flex flex-col items-start gap-2 text-sm">
      <AddedFiles added={added} />
      <AddFile added={added}>Add files…</AddFile>
    </div>
  );
}

/** The button that adds some. */
export function AddFile({
  added,
  variant,
  className,
  children,
}: {
  added: Added;
  children: ReactNode;
} & Pick<ComponentProps<typeof Button>, "variant" | "className">) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        aria-label="Files to send"
        onChange={(e) => {
          const all = [...(e.target.files ?? [])];
          e.target.value = "";
          void added.add(all);
        }}
      />
      <Button
        variant={variant}
        className={className}
        busy={!!added.coming}
        onClick={() => input.current?.click()}
      >
        {children}
      </Button>
    </>
  );
}

/** What was added so far, and what comes. */
export function AddedFiles({ added }: { added: Added }) {
  return (
    <>
      {added.files.length > 0 && (
        <ul aria-label="Files to send" className="flex flex-col gap-1 text-sm">
          {added.files.map((f) => (
            <li key={f.id} className="flex flex-wrap items-center gap-2">
              <span className="break-all">{f.name}</span>
              <span className="text-fg-muted">{formatBytes(f.size)}</span>
              <Button
                size="sm"
                variant="ghost"
                aria-label={`Remove ${f.name}`}
                onClick={() => added.remove(f.id)}
              >
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
      {added.coming && (
        <p role="status" className="text-sm break-all text-fg-muted">
          {added.coming.name}: {added.coming.percent} %
        </p>
      )}
      {added.errors.length > 0 && (
        <Notice tone="danger">
          <ul className="flex flex-col gap-1">
            {added.errors.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
        </Notice>
      )}
    </>
  );
}

const why: Partial<Record<TicketFileState, string>> = {
  [TicketFileState.WAITS]: "A server looks at it for viruses. You can have it in a minute.",
  [TicketFileState.UNSEEN]: "Nobody has looked at it for viruses.",
  [TicketFileState.GONE]: "Deleted, half a year after the ticket was closed.",
};

/** Whether a server still looks at a file. Then the page looks more often how it is. */
export function filesWait(messages: { files: TicketFile[] }[] | undefined): boolean {
  return !!messages?.some((m) => m.files.some((f) => f.state === TicketFileState.WAITS));
}

/** The files of a message. Pictures are shown as the server has drawn them anew, and all else is saved. */
export function FilesOf({ files, leftOut }: { files: TicketFile[]; leftOut: string[] }) {
  if (files.length === 0 && leftOut.length === 0) return null;
  return (
    <div className="flex flex-col gap-2">
      {files.length > 0 && (
        <ul aria-label="Files" className="flex flex-col gap-3">
          {files.map((f) => (
            <OneFile key={f.id} file={f} />
          ))}
        </ul>
      )}
      {leftOut.length > 0 && (
        <p className="break-words text-fg-muted">Not taken: {leftOut.join(", ")}.</p>
      )}
    </div>
  );
}

function OneFile({ file: f }: { file: TicketFile }) {
  const client = createClient(TicketFileService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const there = f.state === TicketFileState.CLEAN || f.state === TicketFileState.UNSEEN;

  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      const { content } = await client.readTicketFile({ id: f.id });
      saveFile(f.name, "application/octet-stream", content);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <li className="flex flex-col items-start gap-1">
      {there && f.picture && <Picture file={f} />}
      <div className="flex flex-wrap items-center gap-2">
        <span className="break-all">{f.name}</span>
        <span className="text-fg-muted">{formatBytes(f.size)}</span>
        {there && (
          <Button size="sm" busy={busy} aria-label={`Save ${f.name}`} onClick={() => void save()}>
            Save
          </Button>
        )}
      </div>
      {f.state === TicketFileState.HARMFUL ? (
        <p className="break-words text-danger-fg">
          It was harmful, and is deleted. The scanner calls it {f.virus}.
        </p>
      ) : (
        why[f.state] && <p className="text-fg-muted">{why[f.state]}</p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function Picture({ file: f }: { file: TicketFile }) {
  const [large, setLarge] = useState(false);
  const { data } = useQuery(
    TicketFileService.method.readTicketFile,
    { id: f.id, picture: true },
    { staleTime: Number.POSITIVE_INFINITY, retry: false },
  );
  if (!data) return null;
  return (
    <button
      type="button"
      aria-label={large ? `Show ${f.name} small` : `Show ${f.name} large`}
      onClick={() => setLarge(!large)}
      className="rounded-md border border-line bg-surface outline-none focus-visible:ring-2 focus-visible:ring-focus"
    >
      <img
        src={`data:${data.contentType};base64,${base64Encode(data.content)}`}
        alt={f.name}
        className={
          large ? "max-w-full rounded-md" : "max-h-48 max-w-full rounded-md object-contain"
        }
      />
    </button>
  );
}

/** A field for something secret, which is not part of the text. */
export function Secret({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const [open, setOpen] = useState(false);
  if (!open && !value) {
    return (
      <div>
        <Button size="sm" onClick={() => setOpen(true)}>
          Add something secret…
        </Button>
      </div>
    );
  }
  return (
    <div className="flex w-full flex-col items-start gap-2">
      <TextArea
        label="Something secret"
        hint="Such as a password of the host that you come from. It is sealed. Your host reads it with a click, and it is erased when the ticket is closed."
        className="w-full"
        rows={2}
        maxLength={4000}
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <Button
        size="sm"
        onClick={() => {
          onChange("");
          setOpen(false);
        }}
      >
        Nothing secret
      </Button>
    </div>
  );
}
