// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Card, cx } from "@innkeeper/ui";
import { SquareTerminal } from "lucide-react";
import { lazy, Suspense, useState } from "react";

const TerminalSession = lazy(() =>
  import("./TerminalSession.tsx").then((m) => ({ default: m.TerminalSession })),
);

/**
 * A shell as the project's user on its server, in its cage (ADR-0024,
 * decision 5). Only people who manage the project see it.
 */
export function TerminalCard({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const [opened, setOpened] = useState(0);
  if (!canManage) return null;
  return (
    // Open, it takes the whole width.
    <Card title="Command line" className={cx(opened > 0 && "order-first col-span-full")}>
      {opened > 0 ? (
        <Suspense fallback={<p className="text-sm text-fg-muted">Loading the terminal…</p>}>
          <TerminalSession
            key={opened}
            projectId={projectId}
            onClose={() => setOpened(0)}
            onAgain={() => setOpened((n) => n + 1)}
          />
        </Suspense>
      ) : (
        <div className="flex flex-col items-start gap-3">
          <p className="text-sm text-fg-muted">
            For whoever knows it. It sees the files of this project only, and closes after 30
            minutes without a word. What you type is not recorded.
          </p>
          <Button onClick={() => setOpened(1)}>
            <SquareTerminal aria-hidden size={14} />
            Open the command line
          </Button>
        </div>
      )}
    </Card>
  );
}
