// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useStepUp } from "../StepUp.tsx";

/**
 * Runs what a button does, with a passkey if that is wanted, and says what went wrong. Afterwards, the
 * page is read again, unless there is something else to do. Other pages, such as the list, read theirs
 * again once somebody is there.
 */
export function useAction(onChange: () => Promise<unknown>) {
  const stepUp = useStepUp();
  const queries = useQueryClient();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  async function run(
    what: string,
    action: () => Promise<unknown>,
    after: () => Promise<unknown> = onChange,
  ): Promise<boolean> {
    setBusy(what);
    setError(undefined);
    try {
      await stepUp(action);
      await queries.invalidateQueries({ refetchType: "none" });
      await after();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setBusy("");
    }
  }
  return { busy, error, run };
}
