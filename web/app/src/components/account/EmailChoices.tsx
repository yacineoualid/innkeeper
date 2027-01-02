// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { NoticeKind, type NoticePlace, NoticeService } from "@innkeeper/api";
import { Card, Notice, Switch } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";

const kinds: Record<NoticeKind, { label: string; hint: string } | undefined> = {
  [NoticeKind.UNSPECIFIED]: undefined,
  [NoticeKind.SITES]: {
    label: "A site that does not work",
    hint: "Or whose certificate could not be renewed.",
  },
  [NoticeKind.SPACE]: {
    label: "Space that runs out",
    hint: "A project has used up most of its own.",
  },
  [NoticeKind.LIMITS]: {
    label: "A limit that was reached",
    hint: "Visitors were turned away, a program was ended, or a database refused a connection. At most once a day.",
  },
  [NoticeKind.MAIL]: {
    label: "Mail that is stopped",
    hint: "A mailbox or a site behaved like a spammer, and cannot send for now.",
  },
  [NoticeKind.BACKUPS]: { label: "A backup that failed", hint: "Or none for a day." },
  [NoticeKind.SERVERS]: {
    label: "Servers",
    hint: "One is away or nearly full, or a service does not run.",
  },
  [NoticeKind.REPORTS]: {
    label: "Reports",
    hint: "Somebody reported something that is hosted here, such as a false page.",
  },
  [NoticeKind.BILLING]: {
    label: "Sales and taxes",
    hint: "Something about your bills needs you, such as a limit of the tax office.",
  },
  [NoticeKind.UPDATES]: {
    label: "Updates",
    hint: "Your version has a security problem, or an update failed.",
  },
  [NoticeKind.TICKETS_TROUBLE]: {
    label: "Tickets: something does not work",
    hint: "A customer asks for help, and nobody looks after the ticket yet.",
  },
  [NoticeKind.TICKETS_BILLING]: {
    label: "Tickets: bills and contracts",
    hint: "A customer asks, and nobody looks after the ticket yet.",
  },
  [NoticeKind.TICKETS_OTHER]: {
    label: "Tickets: something else",
    hint: "A customer asks, and nobody looks after the ticket yet.",
  },
  [NoticeKind.TICKETS_MINE]: {
    label: "Your tickets",
    hint: "A customer has written in a ticket that you look after.",
  },
};

/** What one wants to get emails about, for each place where one can (ADR-0034). */
export function EmailChoices() {
  const transport = useTransport();
  const { data, refetch } = useQuery(NoticeService.method.listNoticeChoices);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (!data?.emails || data.places.length === 0) return null;

  async function set(place: NoticePlace, kind: NoticeKind, wanted: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      const notices = createClient(NoticeService, transport);
      await notices.setNoticeChoice({ customerId: place.customerId, kind, wanted });
      await refetch();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="What we write to you about">
      <div className="flex flex-col gap-6">
        <p className="text-sm text-fg-muted">
          One email a day while something is wrong, and one when it is over. Bills, answers, and
          emails about your account always come.
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        {data.places.map((place) => (
          <fieldset key={place.customerId} className="flex flex-col gap-4">
            <legend className={data.places.length > 1 ? "mb-3 font-medium" : "sr-only"}>
              {place.customerId
                ? place.choices.some((c) => c.kind === NoticeKind.TICKETS_MINE)
                  ? `About the projects and the customers of ${place.customerName}`
                  : `About the projects of ${place.customerName}`
                : "About your servers and your own projects"}
            </legend>
            {place.choices.map((c) => {
              const kind = kinds[c.kind];
              return (
                kind && (
                  <Switch
                    key={c.kind}
                    label={kind.label}
                    hint={kind.hint}
                    checked={c.wanted}
                    disabled={busy}
                    onChange={(wanted) => void set(place, c.kind, wanted)}
                  />
                )
              );
            })}
          </fieldset>
        ))}
      </div>
    </Card>
  );
}
