// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { CustomerService } from "@innkeeper/api";
import { Button, Card, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { dayIn } from "../../lib/format.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

/** What those who look after a customer should know before they write or call (ADR-0083). */
export function CustomerNote({ customerId }: { customerId: string }) {
  const { can, staff } = useSide();
  const reads = can(Permission.SupportRead);
  const client = createClient(CustomerService, useTransport());
  const { data, error, refetch } = useQuery(
    CustomerService.method.readCustomerNote,
    { customerId },
    { enabled: reads, retry: false },
  );
  const [text, setText] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [wrong, setWrong] = useState<string>();
  if (!reads) return null;
  const note = data?.note;
  const writes = can(Permission.SupportAnswer);

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setWrong(undefined);
    try {
      await client.saveCustomerNote({ customerId, text: text ?? "" });
      await refetch();
      setText(undefined);
    } catch (e) {
      setWrong(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card title={staff ? "Only for you" : "Only for your team"}>
      <div className="flex flex-col items-start gap-2.5">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {text !== undefined ? (
          <form
            aria-label="A note on this customer"
            onSubmit={save}
            className="flex w-full flex-col gap-3"
          >
            <TextArea
              label="What should everybody know who writes to them?"
              hint="They do not see it here, but may ask what you keep about them. Write nothing that you would not say to them."
              rows={5}
              maxLength={2000}
              autoFocus
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
            {wrong && <Notice tone="danger">{wrong}</Notice>}
            <div className="flex flex-wrap gap-2">
              <Button type="submit" variant="primary" busy={busy}>
                Keep it
              </Button>
              <Button onClick={() => setText(undefined)} disabled={busy}>
                Cancel
              </Button>
            </div>
          </form>
        ) : (
          note && (
            <>
              {note.text ? (
                <>
                  <p className="whitespace-pre-line [overflow-wrap:anywhere]">{note.text}</p>
                  <p className="text-fg-muted">
                    {note.name || "Somebody who left"}
                    {note.at && `, on ${dayIn(timestampDate(note.at))}`}
                  </p>
                </>
              ) : (
                <p className="text-fg-muted">
                  Nothing is written here yet, such as when they are on the phone.
                </p>
              )}
              {writes && (
                <Button onClick={() => setText(note.text)}>
                  {note.text ? "Change it" : "Write a note"}
                </Button>
              )}
            </>
          )
        )}
      </div>
    </Card>
  );
}
