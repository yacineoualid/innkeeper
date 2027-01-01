// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { saveText } from "../../lib/saveFile.ts";
import { useAction } from "../domains/useAction.ts";

/** A report of a move without names (ADR-0072). Whoever has moved reads it, and sends it themselves or does not. */
export function HowItWent({
  what,
  write,
  bare = false,
}: {
  /** What it does not have in it, besides names. */
  what: string;
  write: () => Promise<{ fileName: string; text: string }>;
  /** It stands in a window, which has its title already. */
  bare?: boolean;
}) {
  const [report, setReport] = useState<{ fileName: string; text: string }>();
  const { busy, error, run } = useAction(async () => undefined);
  const says = `A short text for the people who make Innkeeper: how many came, how long it took, and what Innkeeper said how often. It has no names, ${what}, and nothing that anybody wrote. Innkeeper sends it nowhere. If somebody asked you how it went, read it and send it to them.`;
  const form = (
    <div className="flex flex-col items-start gap-4">
      {report && (
        // It scrolls, and has to do so with a keyboard, too.
        <section
          // biome-ignore lint/a11y/noNoninteractiveTabindex: see above
          tabIndex={0}
          aria-label="The report"
          className="max-h-96 w-full overflow-auto whitespace-pre-wrap break-words rounded-md border border-line bg-canvas p-3 font-mono text-xs"
        >
          {report.text}
        </section>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          busy={busy === "write"}
          onClick={() => run("write", async () => setReport(await write()))}
        >
          {report ? "Write it again" : "Write the report"}
        </Button>
        {report && (
          <Button variant="primary" onClick={() => saveText(report.fileName, report.text)}>
            Save it
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
  return bare ? (
    <div className="flex flex-col gap-4 text-sm">
      <p className="text-fg-muted">{says}</p>
      {form}
    </div>
  ) : (
    <Card title="How it went, without names" description={says}>
      {form}
    </Card>
  );
}
