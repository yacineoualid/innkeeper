// SPDX-License-Identifier: AGPL-3.0-only

import { useTransport } from "@connectrpc/connect-query";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { makeFirstPasskey } from "../../lib/stepup.ts";
import { passkeysSupported } from "../../lib/webauthn.ts";

/**
 * For somebody who came from the program in which they ordered, and has no passkey yet (ADR-0065,
 * decision 12): what they gain with one, and the button that makes it.
 */
export function FirstPasskeyNotice({ cameFrom }: { cameFrom: string }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function make() {
    setBusy(true);
    setError(undefined);
    try {
      await makeFirstPasskey(transport);
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Notice tone="info" title={`You came here from ${cameFrom}`}>
      <div className="flex flex-col gap-3">
        <p>
          With a passkey, you can also come here directly. And what cannot be undone, such as
          removing a database, asks for one. It is kept by your device, and there is no password to
          remember.
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button
            variant="primary"
            busy={busy}
            disabled={!passkeysSupported()}
            onClick={() => void make()}
          >
            {!busy && <KeyRound aria-hidden size={14} />}
            Make your passkey
          </Button>
        </div>
      </div>
    </Notice>
  );
}
