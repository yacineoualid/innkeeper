// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type GetOldServerResponse,
  type OldServerNeed,
  type SwitchHeld,
  SwitchService,
} from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

const number = (n: number, one: string, many: string) =>
  `${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;

/** Whether nobody needs an old server any more, as far as Innkeeper can see. */
export const nobodyNeeds = (n: OldServerNeed | undefined) =>
  n !== undefined && n.accounts === 0 && n.onItsNameServers === 0 && n.leadingThere === 0;

/** Three in a row could not be switched over: the others wait for a person (ADR-0064). */
export function SwitchesHeld({ id, onChange }: { id: string; onChange: () => Promise<unknown> }) {
  const client = createClient(SwitchService, useTransport());
  const { busy, error, run } = useAction(onChange);
  return (
    <Notice tone="danger" title="No more accounts are switched over">
      <p>
        Three in a row did not work, so the others wait for you. Look at what is wrong with those
        three first. Their old sites go on.
      </p>
      <Button
        size="sm"
        className="mt-2"
        busy={busy === "on"}
        onClick={() => run("on", () => client.goOnWithSwitches({ oldServerId: id }))}
      >
        Go on with the others
      </Button>
      {error && <p className="mt-2">{error}</p>}
    </Notice>
  );
}

/** What has to end before an old server can be switched off (ADR-0064, decision 21 to 23). */
export function StillNeeded({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SwitchService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [held, setHeld] = useState<SwitchHeld[]>([]);
  const [told, setTold] = useState(0);
  const n = data.need;
  // Before the first switch, all of them do.
  if (!n || (n.led === 0 && n.domains === 0)) return null;
  const write = (what: string, ids: string[]) =>
    run(what, async () => {
      const got = await client.sendLetters({ ids });
      setHeld(got.held);
      setTold(got.ids.length);
    });
  const nameOf = (id: string) => data.accounts.find((a) => a.move?.id === id)?.user;
  return (
    <Card title="Who still needs this server">
      <div className="flex flex-col gap-3">
        {nobodyNeeds(n) ? (
          <Notice tone="success" title="Nobody, as far as Innkeeper can see">
            All accounts are live here, and their domains lead here.{" "}
            {n.ledAt
              ? `The last visitor came by way of it on ${formatTime(n.ledAt)}.`
              : "Nobody has come by way of it."}{" "}
            Wait some days more, and look for what is on it besides accounts, before you switch it
            off.
          </Notice>
        ) : (
          <ul className="flex list-disc flex-col gap-2 ps-5">
            {n.accounts > 0 && (
              <li>{number(n.accounts, "account that is", "accounts that are")} not live here.</li>
            )}
            {n.leadingThere > 0 && (
              <li>
                {number(n.leadingThere, "domain", "domains")} of {n.domains} whose site or mail
                still leads there.
                {n.untoldRecords.length > 0 && (
                  <>
                    {" "}
                    For some, the DNS is elsewhere, and only the customer can change it.
                    <span className="mt-2 block">
                      <Button
                        size="sm"
                        busy={busy === "records"}
                        onClick={() => write("records", n.untoldRecords)}
                      >
                        Write to{" "}
                        {number(
                          n.untoldRecords.length,
                          "customer about that",
                          "customers about that",
                        )}
                      </Button>
                    </span>
                  </>
                )}
              </li>
            )}
            {n.onItsNameServers > 0 && (
              <li>
                {number(n.onItsNameServers, "domain", "domains")} of {n.domains} with its name
                servers. If their names are your own, such as ns1 of your domain, give these names
                the address of this server once all domains are here. Then all of them follow at
                once, and no customer has to do anything.
                {n.untoldNameServers.length > 0 && (
                  <>
                    {" "}
                    If they are not, the customers have to enter others.
                    <span className="mt-2 block">
                      <Button
                        size="sm"
                        busy={busy === "servers"}
                        onClick={() => write("servers", n.untoldNameServers)}
                      >
                        Write to{" "}
                        {number(
                          n.untoldNameServers.length,
                          "customer about that",
                          "customers about that",
                        )}
                      </Button>
                    </span>
                  </>
                )}
              </li>
            )}
          </ul>
        )}
        {!nobodyNeeds(n) && n.led > 0 && (
          <p className="text-fg-muted">
            It leads visitors of {number(n.led, "account", "accounts")} here.{" "}
            {n.ledAt
              ? `The last one came ${formatTime(n.ledAt)}.`
              : "Nobody has come that way yet."}
          </p>
        )}
        {told > 0 && (
          <Notice tone="success">
            {number(told, "customer has", "customers have")} a letter that says what to change.
          </Notice>
        )}
        {held.length > 0 && (
          <Notice tone="warning" title="These did not get one">
            <ul className="list-disc ps-5">
              {held.map((h) => (
                <li key={h.id} className="break-words">
                  {nameOf(h.id)}: {h.why}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
