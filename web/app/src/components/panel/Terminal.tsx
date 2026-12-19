// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Card } from "@innkeeper/ui";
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
    <Card title="Terminal">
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
            A shell as the project's user, in its sandbox: it sees the project's own files only. It
            closes after 30 minutes without input. What you type is not recorded.
          </p>
          <Button onClick={() => setOpened(1)}>
            <SquareTerminal aria-hidden size={14} />
            Open terminal
          </Button>
        </div>
      )}
    </Card>
  );
}
