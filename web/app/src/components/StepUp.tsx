// SPDX-License-Identifier: AGPL-3.0-only

import { useTransport } from "@connectrpc/connect-query";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { KeyRound } from "lucide-react";
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { confirmWithPasskey, isStepUpRequired, StepUpCancelled } from "../lib/stepup.ts";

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

  async function confirm() {
    setBusy(true);
    setError(undefined);
    try {
      await confirmWithPasskey(transport);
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
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const confirmRef = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open
      initialFocus={confirmRef}
      onOpenChange={(open) => !open && !busy && onCancel()}
      title="Confirm it is you"
      description="This change needs your passkey. Use it to confirm, then the change goes ahead."
      footer={
        <>
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
          <Button ref={confirmRef} variant="primary" busy={busy} onClick={onConfirm}>
            {!busy && <KeyRound aria-hidden size={14} />}
            Use passkey
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
