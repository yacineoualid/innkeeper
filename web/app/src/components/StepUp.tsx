// SPDX-License-Identifier: AGPL-3.0-only

import { useTransport } from "@connectrpc/connect-query";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { useCurrentUser } from "../lib/session.ts";
import {
  confirmWithPasskey,
  isStepUpRequired,
  makeFirstPasskey,
  StepUpCancelled,
} from "../lib/stepup.ts";

type RunWithStepUp = <T>(action: () => Promise<T>) => Promise<T>;

const StepUpContext = createContext<RunWithStepUp | null>(null);

interface Pending {
  resolve: () => void;
  reject: (reason: unknown) => void;
}

/**
 * Lets pages run sensitive actions. If the control plane asks for a recent
 * passkey (ADR-0010), a dialog asks the person to confirm, then the action
 * runs once more. The confirmation starts from a click, which some browsers
 * require before they show a passkey prompt.
 */
export function StepUpProvider({ children }: { children: ReactNode }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [pending, setPending] = useState<Pending | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = useCallback<RunWithStepUp>(async (action) => {
    try {
      return await action();
    } catch (e) {
      if (!isStepUpRequired(e)) throw e;
      await new Promise<void>((resolve, reject) => setPending({ resolve, reject }));
      return action();
    }
  }, []);

  async function confirm(first: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      await (first ? makeFirstPasskey(transport) : confirmWithPasskey(transport));
      if (first) void queries.invalidateQueries();
      pending?.resolve();
      setPending(null);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  function cancel() {
    pending?.reject(new StepUpCancelled());
    setPending(null);
    setError(undefined);
  }

  return (
    <StepUpContext.Provider value={run}>
      {children}
      {pending && <StepUpDialog busy={busy} error={error} onConfirm={confirm} onCancel={cancel} />}
    </StepUpContext.Provider>
  );
}

/** Returns a function that runs a sensitive action, asking for a passkey if needed. */
export function useStepUp(): RunWithStepUp {
  const run = useContext(StepUpContext);
  if (!run) throw new Error("useStepUp needs a StepUpProvider");
  return run;
}

/** A dialog of its own, so that it opens above the one that may have led to it. */
function StepUpDialog({
  busy,
  error,
  onConfirm,
  onCancel,
}: {
  busy: boolean;
  error?: string;
  /** first is for somebody who has no passkey yet, and makes one. */
  onConfirm: (first: boolean) => void;
  onCancel: () => void;
}) {
  const confirmRef = useRef<HTMLButtonElement>(null);
  const { data: me } = useCurrentUser();
  const first = !!me && me.cameFrom !== "" && !me.hasPasskey;
  return (
    <Dialog
      open
      initialFocus={confirmRef}
      onOpenChange={(open) => !open && !busy && onCancel()}
      title={first ? "Make a passkey first" : "Confirm it is you"}
      description={
        first
          ? "This change needs a passkey, and you have none yet. Your device keeps it: there is no password to remember. Once it is made, the change goes ahead."
          : "This change needs your passkey. Use it to confirm, then the change goes ahead."
      }
      footer={
        <>
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
          <Button ref={confirmRef} variant="primary" busy={busy} onClick={() => onConfirm(first)}>
            {!busy && <KeyRound aria-hidden size={14} />}
            {first ? "Make your passkey" : "Use passkey"}
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
