// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { TerminalService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { inputQueue, terminalTheme } from "../../lib/terminal.ts";

/**
 * An open terminal, drawn by xterm.js. It is its own module, so that the
 * panel loads xterm.js only when a terminal opens.
 */
export function TerminalSession({
  projectId,
  onClose,
  onAgain,
}: {
  projectId: string;
  onClose: () => void;
  onAgain: () => void;
}) {
  const transport = useTransport();
  const box = useRef<HTMLElement>(null);
  const [state, setState] = useState<"connecting" | "open" | "ended">("connecting");
  const [ended, setEnded] = useState<string>();
  const [error, setError] = useState<string>();

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const term = new XTerm({
      cursorBlink: true,
      fontFamily:
        getComputedStyle(document.documentElement).getPropertyValue("--ik-font-mono") ||
        "monospace",
      fontSize: 14,
      theme: terminalTheme(getComputedStyle(document.documentElement)),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    fit.fit();
    const client = createClient(TerminalService, transport);
    const abort = new AbortController();
    let session = "";
    const encoder = new TextEncoder();
    const typed = inputQueue(
      (data) => client.sendTerminalInput({ sessionId: session, data }),
      (e) => setError(errorMessage(e)),
    );
    const onData = term.onData((d) => typed.push(encoder.encode(d)));
    const onResize = term.onResize(({ cols, rows }) => {
      if (session) void client.resizeTerminal({ sessionId: session, cols, rows }).catch(() => {});
    });
    const observer =
      typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(() => fit.fit());
    observer?.observe(el);

    void (async () => {
      try {
        const stream = client.openTerminal(
          { projectId, cols: Math.max(term.cols, 10), rows: Math.max(term.rows, 2) },
          { signal: abort.signal },
        );
        for await (const out of stream) {
          if (out.sessionId) {
            session = out.sessionId;
            setState("open");
            typed.start();
            term.focus();
          }
          if (out.data.length > 0) term.write(out.data);
          if (out.ended) {
            setEnded(out.reason);
            setState("ended");
          }
        }
      } catch (e) {
        if (!abort.signal.aborted) {
          setError(errorMessage(e));
          setState("ended");
        }
      }
    })();

    return () => {
      abort.abort();
      observer?.disconnect();
      onData.dispose();
      onResize.dispose();
      term.dispose();
    };
  }, [projectId, transport]);

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-fg-muted" aria-live="polite">
          {state === "connecting" && "Starting the shell on the project's server…"}
          {state === "open" && "Connected. The shell runs in the project's sandbox."}
          {state === "ended" && !error && `The terminal closed: ${ended ?? "it ended"}.`}
        </p>
        <div className="flex gap-2">
          {state === "ended" && <Button onClick={onAgain}>Open again</Button>}
          <Button onClick={onClose}>{state === "ended" ? "Done" : "Close terminal"}</Button>
        </div>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <section
        ref={box}
        aria-label="Terminal"
        className="h-96 overflow-hidden rounded-md border border-line bg-raised p-2"
      />
    </div>
  );
}
