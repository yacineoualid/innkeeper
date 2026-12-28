// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type DomainMove, MoveNeeds, type OwnDomain, OwnDomainService } from "@innkeeper/api";
import { Button, Card, Dialog, DialogClose, Field, Notice } from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { formatDate, sentence } from "../../lib/format.ts";
import { useAction } from "./useAction.ts";

/** A domain on its way here from another provider (ADR-0053, decision 28). */
export function Moving({
  customerId,
  domain: d,
  move: m,
  canManage,
  onChange,
}: {
  customerId: string;
  domain: OwnDomain;
  move: DomainMove;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const until = m.until ? formatDate(m.until) : "30 days after the order";
  if (m.needs !== MoveNeeds.UNSPECIFIED) {
    return (
      <Needs
        customerId={customerId}
        domain={d}
        move={m}
        until={until}
        canManage={canManage}
        onChange={onChange}
      />
    );
  }
  if (m.waitsForHolder) {
    return (
      <Notice tone="warning" title="Its holder has to say yes">
        The registrar has written to the email address of the holder. Look for that email, and agree
        to the move there. Until then, the domain stays where it is.
      </Notice>
    );
  }
  return (
    <Notice tone="info" title="It is on its way here">
      {m.onItsWay
        ? "Its registry has the order. Some registries take minutes for this, and others some days, as its present provider may say no in that time."
        : "We make its DNS, and then ask its registry for it."}{" "}
      Until then, its site and its mail go on as they are. You get an email once it is here.
    </Notice>
  );
}

const why: Record<MoveNeeds, { title: string; text: string }> = {
  [MoveNeeds.UNSPECIFIED]: { title: "", text: "" },
  [MoveNeeds.CODE]: {
    title: "The code is not right",
    text: "Its registry does not take the code that you entered. Get a new one from its present provider: some codes hold for some days only.",
  },
  [MoveNeeds.UNLOCK]: {
    title: "It is locked, or too young to move",
    text: "Have its present provider take the lock off. With many endings, 60 days have to pass, too, after a domain was registered, was moved, or got another holder.",
  },
  [MoveNeeds.AGAIN]: {
    title: "Its present provider did not let it go",
    text: "Ask there why. Then try it again.",
  },
};

/** What somebody has to do before it goes on. */
function Needs({
  customerId,
  domain: d,
  move: m,
  until,
  canManage,
  onChange,
}: {
  customerId: string;
  domain: OwnDomain;
  move: DomainMove;
  until: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OwnDomainService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(onChange);
  const [code, setCode] = useState("");
  const [missing, setMissing] = useState(false);
  const [leaves, setLeaves] = useState(false);
  const wantsCode = m.needs === MoveNeeds.CODE;

  async function again(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const none = wantsCode && !code.trim();
    setMissing(none);
    if (none) return;
    await run("again", () =>
      client.moveOwnDomainAgain({ customerId, id: d.id, code: code.trim() }),
    );
  }
  async function stop() {
    // It is not one of theirs any more then, so there is nothing left to show here.
    await run(
      "stop",
      () => client.stopOwnMove({ customerId, id: d.id }),
      () => navigate({ to: "/panel/domains" }),
    );
  }

  return (
    <>
      <Notice tone="warning" title={why[m.needs].title}>
        <p>{why[m.needs].text}</p>
        {m.why && <p>{`The registry says: ${sentence(m.why)}`}</p>}
        <p>
          You can try it until {until}. After that, the order ends, and you get your money back.
          Until then, its site and its mail go on as they are.
        </p>
      </Notice>
      {canManage && (
        <Card title="Go on with the move">
          <form onSubmit={again} noValidate aria-label="Go on with the move">
            <div className="flex flex-col items-start gap-4">
              <div className="w-full max-w-md">
                <Field
                  label="Code for moving"
                  hint={wantsCode ? undefined : "Leave it empty if it is still the same one."}
                  error={missing ? "Enter the new code." : undefined}
                  autoCapitalize="none"
                  autoComplete="off"
                  autoCorrect="off"
                  spellCheck={false}
                  maxLength={100}
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                />
              </div>
              {error && !leaves && <Notice tone="danger">{error}</Notice>}
              <div className="flex flex-wrap gap-3">
                <Button type="submit" variant="primary" busy={busy === "again"}>
                  Try again
                </Button>
                <Dialog
                  title={`Leave ${d.name} where it is?`}
                  description="The order ends, and what you paid for it goes back to you. The domain stays with its present provider, and nothing about it changes."
                  trigger={<Button disabled={busy !== ""}>Leave it where it is…</Button>}
                  open={leaves}
                  onOpenChange={setLeaves}
                  footer={
                    <>
                      <DialogClose asChild>
                        <Button disabled={busy !== ""}>Cancel</Button>
                      </DialogClose>
                      <Button variant="danger" busy={busy === "stop"} onClick={() => void stop()}>
                        End the order
                      </Button>
                    </>
                  }
                >
                  {error && leaves && <Notice tone="danger">{error}</Notice>}
                </Dialog>
              </div>
            </div>
          </form>
        </Card>
      )}
    </>
  );
}
