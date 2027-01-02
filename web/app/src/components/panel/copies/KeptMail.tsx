// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { type HeldMail, type Site, WordPressService } from "@innkeeper/api";
import { Aside, Button, Card, EmptyState, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { atWhen } from "../../../lib/glance.ts";

const subjectOf = (m: HeldMail) => m.subject.trim() || "Without a subject";

/** The mail that a copy would have sent (ADR-0087, decision 6). Its own code wrote it: it is shown as text. */
export function KeptMail({ site }: { site: Site }) {
  const list = useQuery(
    WordPressService.method.listHeldMails,
    { siteId: site.id },
    { retry: false },
  );
  const [open, setOpen] = useState<HeldMail>();
  const mails = list.data?.mails;
  return (
    <Card
      title="Nobody got any of this"
      actions={
        <Button busy={list.isFetching} onClick={() => void list.refetch()}>
          Look again
        </Button>
      }
    >
      <div className="flex flex-col gap-4">
        <p className="max-w-prose text-fg-muted">
          This is what the copy would have sent, the newest first. The last 200 are kept, and go
          with the copy.
        </p>
        {list.error && <Notice tone="danger">{errorMessage(list.error)}</Notice>}
        {list.isPending && <p className="text-fg-muted">Loading…</p>}
        {mails?.length === 0 && (
          <EmptyState title="No mail yet">
            Order something in the copy, or write to it by its form: then you see here what would
            have gone out.
          </EmptyState>
        )}
        {mails && mails.length > 0 && (
          <ul
            aria-label="Mail that was not sent"
            className="divide-y divide-line border-y border-line"
          >
            {mails.map((m) => (
              <li key={m.id}>
                <button
                  type="button"
                  onClick={() => setOpen(m)}
                  className="flex min-h-11 w-full flex-wrap justify-between gap-x-4 gap-y-0.5 py-2.5 text-start focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                >
                  <span className="min-w-0 flex-[1_1_16rem]">
                    <span className="block font-medium [overflow-wrap:anywhere]">
                      {subjectOf(m)}
                    </span>{" "}
                    <span className="block text-fg-muted [overflow-wrap:anywhere]">
                      to {m.to.join(", ") || "nobody"}
                    </span>
                  </span>{" "}
                  <span className="text-fg-muted">
                    {m.heldAt && atWhen(timestampDate(m.heldAt))}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      <Aside
        title={open ? subjectOf(open) : ""}
        description="This was not sent"
        open={!!open}
        wide
        onClose={() => setOpen(undefined)}
      >
        {open && <OneMail site={site} mail={open} />}
      </Aside>
    </Card>
  );
}

function OneMail({ site, mail }: { site: Site; mail: HeldMail }) {
  const { data, error } = useQuery(
    WordPressService.method.readHeldMail,
    { siteId: site.id, mailId: mail.id },
    { retry: false },
  );
  const m = data?.mail;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!m) return <p className="text-fg-muted">Loading…</p>;
  return (
    <div className="flex flex-col gap-4 text-sm">
      <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1.5 [&_dd]:[overflow-wrap:anywhere] [&_dt]:text-fg-muted">
        <dt>To</dt>
        <dd>{m.to.join(", ")}</dd>
        {m.from && (
          <>
            <dt>From</dt>
            <dd>{m.from}</dd>
          </>
        )}
        {m.heldAt && (
          <>
            <dt>Written</dt>
            <dd>{atWhen(timestampDate(m.heldAt))}</dd>
          </>
        )}
        {m.attachments.length > 0 && (
          <>
            <dt>With it</dt>
            <dd>{m.attachments.join(", ")}</dd>
          </>
        )}
      </dl>
      <p className="whitespace-pre-wrap rounded-md bg-track px-4 py-3 [overflow-wrap:anywhere]">
        {m.text || "There is no text in it."}
      </p>
    </div>
  );
}
