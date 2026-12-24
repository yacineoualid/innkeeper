// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { FirewallService, type Listener, type OwnPort, OwnPortSchema } from "@innkeeper/api";
import { Button, Checkbox, Dialog, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { portKey, portLabel } from "../../lib/firewall.ts";

/** Asks which of the programs that listen stay open, before the firewall is on. */
export function TurnOn({
  nodeId,
  own,
  busy,
  problem,
  onClose,
  onTurnOn,
}: {
  nodeId: string;
  own: OwnPort[];
  busy: boolean;
  problem: string | undefined;
  onClose: () => void;
  onTurnOn: (ports: OwnPort[]) => Promise<void>;
}) {
  const { data, error, isPending } = useQuery(
    FirewallService.method.listListeners,
    { nodeId },
    { staleTime: 0, retry: false },
  );
  const closed = (data?.listeners ?? []).flatMap((l) =>
    !l.open && l.listener ? [l.listener] : [],
  );
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());

  function choose(l: Listener, on: boolean) {
    const next = new Set(chosen);
    if (on) next.add(portKey(l));
    else next.delete(portKey(l));
    setChosen(next);
  }
  const more = closed
    .filter((l) => chosen.has(portKey(l)))
    .map((l) => create(OwnPortSchema, { port: l.port, protocol: l.protocol, note: l.program }));

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title="Turn the firewall on"
      description="It closes everything but the ports in the list. You have two minutes to see whether you still get in, and to keep it. Otherwise the server turns it off again by itself."
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button
            variant="primary"
            busy={busy}
            disabled={isPending}
            onClick={() => void onTurnOn([...own, ...more])}
          >
            Turn it on and try
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        {isPending && <p className="text-fg-muted">Asking the server what listens on it…</p>}
        {error && (
          <Notice tone="warning">
            The server could not say what listens on it: {errorMessage(error)}
          </Notice>
        )}
        {data && closed.length === 0 && (
          <p>Nothing else on this server can be reached from outside now.</p>
        )}
        {closed.length > 0 && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-2 font-medium">
              These can be reached now. Choose the ones that stay open:
            </legend>
            {closed.map((l) => (
              <Checkbox
                key={portKey(l)}
                label={describe(l)}
                checked={chosen.has(portKey(l))}
                onChange={(e) => choose(l, e.target.checked)}
              />
            ))}
          </fieldset>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
      </div>
    </Dialog>
  );
}

function describe(l: Listener): string {
  const who = l.program ? `${l.program}${l.user ? ` (${l.user})` : ""}` : "an unknown program";
  return `${portLabel(l)}: ${who}`;
}
