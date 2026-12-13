// SPDX-License-Identifier: AGPL-3.0-only

import { useTransport } from "@connectrpc/connect-query";
import { Button, Notice } from "@innkeeper/ui";
import { KeyRound } from "lucide-react";
import {
  createContext,
  type KeyboardEvent,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";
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
  const title = useId();
  const confirmRef = useRef<HTMLButtonElement>(null);
  useEffect(() => confirmRef.current?.focus(), []);

  function onKeyDown(event: KeyboardEvent) {
    if (event.key === "Escape" && !busy) onCancel();
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4">
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={title}
        onKeyDown={onKeyDown}
        className="flex w-full max-w-sm flex-col gap-4 rounded-xl border border-line bg-raised p-5 shadow-lg"
      >
        <h2 id={title} className="text-base font-semibold">
          Confirm it is you
        </h2>
        <p className="text-sm text-fg-muted">
          This change needs your passkey. Use it to confirm, then the change goes ahead.
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex justify-end gap-2">
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
          <Button ref={confirmRef} variant="primary" busy={busy} onClick={onConfirm}>
            {!busy && <KeyRound aria-hidden size={14} />}
            Use passkey
          </Button>
        </div>
      </div>
    </div>
  );
}
