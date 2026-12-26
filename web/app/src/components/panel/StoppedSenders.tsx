// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { MailService, type StoppedSender } from "@innkeeper/api";
import { Button, Checkbox, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeStop } from "../../lib/mail.ts";

/** The mailboxes and sites of a project that cannot send for now (ADR-0038). */
export function StoppedSenders({
  projectId,
  stopped,
  canManage,
  onChange,
}: {
  projectId: string;
  stopped: StoppedSender[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  return stopped.map((s) => (
    <Stopped key={s.id} projectId={projectId} stop={s} canManage={canManage} onChange={onChange} />
  ));
}

function Stopped({
  projectId,
  stop: s,
  canManage,
  onChange,
}: {
  projectId: string;
  stop: StoppedSender;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [sendHeld, setSendHeld] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const who = s.mailboxId ? s.sender : "The project’s sites and apps";
  const { what, help } = describeStop(s);

  if (s.letGo) {
    return (
      <Notice tone="info" title={`${who} can send again in a moment`}>
        The server is being told.
      </Notice>
    );
  }

  async function letGo() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(MailService, transport).letSendAgain({
        projectId,
        stopId: s.id,
        sendHeld,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Notice tone="danger" title={`${who} cannot send mail for now`}>
      <div className="flex flex-col gap-3">
        <p>
          {what} That was before {formatTime(s.at)}. Spammers do that, and one of them is enough for
          others to refuse all mail from this server. Mail to {s.mailboxId ? "it" : "the project"}{" "}
          still arrives.
        </p>
        {s.examples.length > 0 && (
          <ul aria-label={`What was seen of ${s.sender}`} className="list-disc pl-5 text-sm">
            {s.examples.map((e) => (
              <li key={e} className="wrap-anywhere">
                {e}
              </li>
            ))}
          </ul>
        )}
        <p>{help}</p>
        {canManage && (
          <>
            {s.held > 0 && (
              <Checkbox
                label={
                  s.held === 1
                    ? "Send the message that was held back, too"
                    : `Send the ${s.held.toLocaleString("en")} messages that were held back, too`
                }
                hint="Otherwise they are deleted. Choose this only if you know what they are."
                checked={sendHeld}
                onChange={(e) => setSendHeld(e.target.checked)}
              />
            )}
            {s.needsPasswords && (
              <p className="font-medium">
                First take back all passwords that it had, and add new ones.
              </p>
            )}
            {error && <p role="alert">{error}</p>}
            <div>
              <Button
                aria-label={`Let ${s.mailboxId ? s.sender : "the project"} send again`}
                busy={busy}
                disabled={s.needsPasswords}
                onClick={() => void letGo()}
              >
                Let it send again
              </Button>
            </div>
          </>
        )}
      </div>
    </Notice>
  );
}
