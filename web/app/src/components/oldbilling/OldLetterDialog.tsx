// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { OldBillingService } from "@innkeeper/api";
import { Button, Dialog, DialogClose, Notice, SkeletonText } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { useAction } from "../domains/useAction.ts";

/** What somebody would be written who is here, and the button that sends it. */
export function OldLetterDialog({
  number,
  name,
  note,
  canSend,
  onChange,
  onClose,
}: {
  number: bigint;
  name: string;
  /** What the host has to say besides. */
  note: string;
  /** Whether there is an email relay. */
  canSend: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const client = createClient(OldBillingService, useTransport());
  const { data, error } = useQuery(OldBillingService.method.readOldLetter, { number, note });
  const { busy, error: wrong, run } = useAction(onChange);
  return (
    <Dialog
      open
      onOpenChange={onClose}
      title={`Letter to ${name}`}
      description={data && `It goes to ${data.to.join(", ")}.`}
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <SkeletonText lines={8} />}
        {data && (
          <div className="flex flex-col gap-2 rounded-md border border-line p-3">
            <p className="break-words font-medium">{data.subject}</p>
            <p className="whitespace-pre-wrap break-words">{data.text}</p>
          </div>
        )}
        {!canSend && (
          <Notice tone="info">
            There is no email relay in the Settings. Without one, no letter goes out.
          </Notice>
        )}
        {wrong && <Notice tone="danger">{wrong}</Notice>}
        <div className="flex flex-wrap justify-end gap-3">
          <DialogClose asChild>
            <Button>Close</Button>
          </DialogClose>
          {data && canSend && (
            <Button
              variant="primary"
              busy={busy === "send"}
              onClick={() =>
                void run("send", () => client.writeToOldClients({ numbers: [number], note })).then(
                  (ok) => ok && onClose(),
                )
              }
            >
              Send it
            </Button>
          )}
        </div>
      </div>
    </Dialog>
  );
}
