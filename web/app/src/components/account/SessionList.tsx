// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { AccountService, type Session } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { Monitor } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { capital, describeUserAgent, formatTime } from "../../lib/format.ts";
import { atWhen } from "../../lib/glance.ts";

/** The signed-in user's sessions, with remote sign-out. */
export function SessionList() {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(AccountService.method.listSessions);
  const [busy, setBusy] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const sessions = data?.sessions ?? [];
  const others = sessions.filter((s) => !s.current);

  async function act(key: string, action: () => Promise<string | undefined>) {
    setBusy(key);
    setActionError(undefined);
    setNotice(undefined);
    try {
      setNotice(await action());
      await refetch();
    } catch (e) {
      setActionError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const account = createClient(AccountService, transport);
  const end = (s: Session) =>
    act(s.id, async () => {
      await account.revokeSession({ id: s.id });
      return `Signed out ${describeUserAgent(s.userAgent)}.`;
    });
  const endOthers = () =>
    act("others", async () => {
      const res = await account.revokeOtherSessions({});
      return res.revoked === 1n
        ? "Signed out 1 other session."
        : `Signed out ${res.revoked} other sessions.`;
    });

  return (
    <Card title="Where you are signed in">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {sessions.length > 0 && (
          <ul
            aria-label="Where you are signed in"
            className="divide-y divide-line border-y border-line text-sm"
          >
            {sessions.map((s) => (
              <li key={s.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
                <Monitor aria-hidden size={20} className="shrink-0 text-fg-muted" />
                <div className="min-w-0 flex-[1_1_10rem]">
                  <p className="font-medium">{describeUserAgent(s.userAgent)}</p>
                  <p className="[overflow-wrap:anywhere] text-fg-muted">
                    {s.current
                      ? "Here and now"
                      : [
                          s.lastSeenAt && capital(atWhen(timestampDate(s.lastSeenAt))),
                          s.ipAddress && `from ${s.ipAddress}`,
                        ]
                          .filter(Boolean)
                          .join(", ")}
                    {s.cameFrom && `. It came from ${s.cameFrom}`}
                  </p>
                </div>
                {!s.current && (
                  <Button
                    busy={busy === s.id}
                    disabled={busy !== undefined}
                    onClick={() => void end(s)}
                    aria-label={`Sign out ${describeUserAgent(s.userAgent)}, signed in ${formatTime(s.createdAt)}`}
                  >
                    Sign out
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {notice && <Notice tone="info">{notice}</Notice>}
        {actionError && <Notice tone="danger">{actionError}</Notice>}
        {others.length > 1 && (
          <div>
            <Button
              busy={busy === "others"}
              disabled={busy !== undefined}
              onClick={() => void endOthers()}
            >
              Sign out everywhere else
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}
