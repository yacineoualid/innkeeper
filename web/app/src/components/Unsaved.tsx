// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Dialog } from "@innkeeper/ui";
import { useBlocker } from "@tanstack/react-router";

/**
 * Asks whoever goes to another page while something is not saved, instead of losing it. The browser asks in its own
 * words before it loads or closes the page.
 */
export function Unsaved({
  when,
  within = false,
  children,
}: {
  when: boolean;
  /** Whether it is also gone if only what is shown of the page changes. */
  within?: boolean;
  children: string;
}) {
  const { status, proceed, reset } = useBlocker({
    // What is said about the page, such as what somebody came for, is no other page.
    shouldBlockFn: ({ current, next }) => when && (within || current.pathname !== next.pathname),
    enableBeforeUnload: () => when,
    withResolver: true,
  });
  if (status !== "blocked") return null;
  return (
    <Dialog
      open
      onOpenChange={(open) => !open && reset()}
      title="It is not saved yet"
      footer={
        <>
          <Button onClick={proceed}>Go without it</Button>
          <Button variant="primary" onClick={reset}>
            Stay here
          </Button>
        </>
      }
    >
      <p>{children}</p>
    </Dialog>
  );
}
