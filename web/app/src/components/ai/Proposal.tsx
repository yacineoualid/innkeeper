// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AiService, type AskProposal } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { useAction } from "../domains/useAction.ts";

/**
 * A step that a language model proposes (ADR-0056, decisions 16 and 17). What happens stands there in our
 * words, and nothing does before somebody clicks.
 */
export function Proposal({ proposal: p }: { proposal: AskProposal }) {
  const client = createClient(AiService, useTransport());
  const [done, setDone] = useState(false);
  const { busy, error, run } = useAction(async () => setDone(true));
  return (
    <section
      aria-label={p.title}
      className="flex flex-col gap-2 rounded-lg border border-line bg-canvas p-4 text-sm"
    >
      <p className="text-fg-muted">The model proposes:</p>
      <p className="font-medium break-words">{p.title}</p>
      <p className="text-fg-muted">{p.about}</p>
      <div role="status" className="flex flex-wrap items-center gap-3">
        {done ? (
          "Done. It can take a moment until you see it."
        ) : (
          <Button
            size="sm"
            busy={busy !== ""}
            aria-label={`Do it: ${p.title}`}
            onClick={() => void run("do", () => client.doProposed({ id: p.id }))}
          >
            Do it
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}
