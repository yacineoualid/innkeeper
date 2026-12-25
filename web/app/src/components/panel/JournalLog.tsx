// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { ProcessLogLine } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { LogOutput } from "./LogOutput.tsx";

/**
 * The end of what a program wrote, which its server's journal keeps, read
 * when asked (ADR-0022): the latest lines, and a button to fetch them again.
 */
export function JournalLog({
  what,
  note,
  data,
  error,
  busy,
  onFetch,
}: {
  /** Whose log it is, such as "api". */
  what: string;
  note: string;
  data: { lines: ProcessLogLine[]; truncated: boolean; readAt?: Timestamp } | undefined;
  error: Error | null;
  busy: boolean;
  onFetch: () => void;
}) {
  return (
    <section
      aria-label={`Logs of ${what}`}
      className="flex flex-col gap-3 rounded-lg border border-line p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-fg-muted">{note}</p>
        <Button busy={busy} onClick={onFetch}>
          Fetch again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && data.lines.length === 0 && <p className="text-sm text-fg-muted">No output yet.</p>}
      {data && data.lines.length > 0 && (
        <LogOutput label={`Output of ${what}`} lines={data.lines} follow />
      )}
      {data && (
        <p className="text-xs text-fg-muted">
          {!data.truncated
            ? "Every line"
            : data.lines.length === 1
              ? "The latest line"
              : `The latest ${data.lines.length} lines`}
          , read {formatTime(data.readAt)}. The server's journal keeps them as long as its size
          allows.
        </p>
      )}
    </section>
  );
}
