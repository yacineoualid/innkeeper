// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Setup, SetupService } from "@innkeeper/api";
import { Button, Dialog, Notice, Rule } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime, sentence } from "../../../lib/format.ts";
import { hostOf, settingNames } from "../../../lib/settings.ts";
import { EmailChecks } from "../EmailChecks.tsx";
import { ProjectMailFields, RelayFields, WatchdogField } from "../Fields.tsx";
import { Change } from "./Change.tsx";

/** Through whom Innkeeper's own emails go, and how the last ones went. */
export function Relay({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [sentTo, setSentTo] = useState<string>();
  const [error, setError] = useState<string>();
  const e = setup.answers?.email;
  const status = setup.emailStatus;
  const [name] = settingNames.relay;

  async function send() {
    setBusy(true);
    setError(undefined);
    setSentTo(undefined);
    try {
      const res = await createClient(SetupService, transport).sendTestEmail({});
      setSentTo(res.address);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
      void queries.invalidateQueries();
    }
  }

  const trouble = error ?? (e?.host ? status?.problem : undefined);
  return (
    <Rule
      name={name}
      holds={
        e?.host
          ? `Goes through ${e.host}`
          : "Goes nowhere: nobody hears of it when something breaks"
      }
      action={
        canManage && (
          <div className="flex flex-wrap gap-2">
            {e?.host && (
              <Button busy={busy} onClick={() => void send()}>
                Send a test email
              </Button>
            )}
            <Change
              setup={setup}
              name={name}
              label={e?.host ? "Change…" : "Set it up…"}
              description="Innkeeper writes when a backup fails, a disk fills up or a site is down, and it sends invitations. All of that goes through the relay of your email provider, or of a service for sending. The connection is always encrypted."
            >
              {(f) => <RelayFields {...f} />}
            </Change>
          </div>
        )
      }
      below={
        (trouble || sentTo) && (
          <div className="flex flex-col gap-3">
            {trouble && (
              <Notice tone="danger">
                {!error &&
                  `An email could not be sent${status?.failedAt ? ` (${formatTime(status.failedAt)})` : ""}. `}
                {trouble}
              </Notice>
            )}
            {sentTo && (
              <Notice tone="info">
                The relay took an email to {sentTo}. If it does not arrive, look among the junk
                mail, and check that the relay may send for the sender's domain.
              </Notice>
            )}
          </div>
        )
      }
    >
      {e?.host
        ? [
            e.sender && `From ${e.sender}.`,
            status?.sentAt && `The relay last took one ${formatTime(status.sentAt)}.`,
          ]
            .filter(Boolean)
            .join(" ")
        : "Only the console shows what is wrong, and nobody gets an invitation by email."}
    </Rule>
  );
}

/** Which way the mail of the projects takes, and whether it would arrive without a relay. */
export function ProjectMail({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const e = setup.answers?.email;
  const through = !!e?.host && e.projects;
  const [checking, setChecking] = useState(false);
  const [name] = settingNames.projectMail;
  return (
    <Rule
      name={name}
      holds={through ? `Goes through ${e.host}, too` : "Goes straight to others"}
      action={
        canManage && (
          <div className="flex flex-wrap gap-2">
            {!through && <Button onClick={() => setChecking(true)}>Would it arrive?</Button>}
            {e?.host && (
              <Change setup={setup} name={name}>
                {(f) => <ProjectMailFields {...f} />}
              </Change>
            )}
          </div>
        )
      }
    >
      {through
        ? e.spf && `The domains' SPF records say ${e.spf}.`
        : `It needs port 25 to other mail servers, and an address with a good name.${e?.host ? "" : " With a relay for what this server sends, it can take the same way."}`}
      <Dialog
        open={checking}
        onOpenChange={setChecking}
        title="Would it arrive?"
        description="Mail from this server itself reaches inboxes only if it can open port 25 to other mail servers, and its addresses have reverse DNS that points back. The look takes up to 20 seconds."
        footer={<Button onClick={() => setChecking(false)}>Done</Button>}
      >
        <EmailChecks />
      </Dialog>
    </Rule>
  );
}

/** Who hears of it when the server that would write is off itself. */
export function Watchdog({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const url = setup.answers?.watchdogUrl ?? "";
  const status = setup.watchdogStatus;
  const [name] = settingNames.watchdog;
  return (
    <Rule
      name={name}
      holds={url ? `${hostOf(url)} tells you` : "Nobody hears of it"}
      action={
        canManage && (
          <Change
            setup={setup}
            name={name}
            label={url ? "Change…" : "Set it up…"}
            description="A service outside can tell you."
          >
            {(f) => <WatchdogField {...f} />}
          </Change>
        )
      }
      below={
        url &&
        status?.problem && (
          <Notice tone="danger">
            It could not be called: {sentence(status.problem)}
            {status.calledAt && ` It last answered ${formatTime(status.calledAt)}.`}
          </Notice>
        )
      }
    >
      {url
        ? `Innkeeper calls it every minute. ${status?.calledAt ? `It last answered ${formatTime(status.calledAt)}.` : "The first call comes within a minute."}`
        : "Innkeeper cannot write when its own server is off. A service outside can."}
    </Rule>
  );
}
