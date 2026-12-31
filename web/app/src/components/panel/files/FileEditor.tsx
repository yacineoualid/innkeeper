// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FileService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { lazy, type ReactNode, Suspense, useCallback, useMemo, useRef, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import {
  baseName,
  decodeText,
  encodeText,
  languageFor,
  maxEditorBytes,
  modeString,
} from "../../../lib/files.ts";
import { formatTime } from "../../../lib/format.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { Unsaved } from "../../Unsaved.tsx";
import type { CodeEditorHandle } from "../CodeEditor.tsx";

const CodeEditor = lazy(() => import("../CodeEditor.tsx").then((m) => ({ default: m.CodeEditor })));

/** A text file, open in the editor. */
export function FileEditor({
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

  const name = baseName(path);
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
          <h2 className="font-mono text-sm break-all">{path}</h2>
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
          <Button onClick={onClose}>Close</Button>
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
      <Unsaved when={dirty} within>
        {`${name} has changes that are not saved.`}
      </Unsaved>
    </div>
  );
}
