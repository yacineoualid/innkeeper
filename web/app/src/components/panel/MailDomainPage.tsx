// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type ListMailResponse, type MailDomain, MailService, MailUse } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { useState } from "react";
import type { Asked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { describeMailState, describeMailUse } from "../../lib/mail.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { MailAddresses } from "./MailAddresses.tsx";
import { Mailboxes, type NewPassword, PasswordNotice, ProgramSettings } from "./Mailboxes.tsx";
import { MailRecords } from "./MailRecords.tsx";
import { MailReports } from "./MailReports.tsx";
import { ShowDomain } from "./ShowDomain.tsx";

/** A domain with its mailboxes, addresses and records (ADR-0037). */
export function MailDomainPage({
  domain: d,
  asked,
  mail,
  canManage,
  onChange,
  onBack,
}: {
  domain: MailDomain;
  /** What somebody came for. */
  asked?: Asked;
  mail: ListMailResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onBack: () => void;
}) {
  const staff = isStaff(useCurrentUser().data);
  // A password that was just made, which nobody sees again.
  const [made, setMade] = useState<NewPassword>();
  const use = describeMailUse(d.use);
  const state = describeMailState(d.state);
  const boxes = mail.mailboxes.filter((m) => m.domainId === d.id);
  const addresses = mail.addresses.filter((a) => a.domainId === d.id);
  const records = <MailRecords domain={d} canManage={canManage} onChange={onChange} />;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <div>
          <Button variant="ghost" onClick={onBack}>
            All domains with mail
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-xl font-semibold break-all">{d.name}</h2>
          <Badge tone={use.tone}>{use.label}</Badge>
          {!d.proof && <Badge tone={state.tone}>{state.label}</Badge>}
        </div>
        {staff && d.message && <Notice tone="danger">{d.message}</Notice>}
      </div>
      {d.proof && (
        <ShowDomain
          proof={d.proof}
          projectId={d.projectId}
          what="It has no mail here until you show that it is yours"
          canManage={canManage}
          onChange={onChange}
        />
      )}
      {made && (
        <PasswordNotice made={made} server={mail.server} onDone={() => setMade(undefined)} />
      )}
      {/* What is to be done comes first: before the mail is here the mailboxes, and if it left, why. */}
      {d.use === MailUse.NO_LONGER && records}
      <Mailboxes
        domain={d}
        asked={asked}
        mailboxes={boxes}
        addresses={addresses}
        usual={mail.usualSizeBytes}
        looksForSpam={mail.looksForSpam}
        mayOpen={mail.mayOpen}
        canManage={canManage}
        onChange={onChange}
        onPassword={setMade}
      />
      <MailAddresses
        domain={d}
        asked={asked?.part === "address" ? asked : undefined}
        mailboxes={boxes}
        addresses={addresses}
        canManage={canManage}
        onChange={onChange}
      />
      {d.use !== MailUse.NO_LONGER && records}
      <MailReports domain={d} canManage={canManage} onChange={onChange} />
      {boxes.length > 0 && (
        <ProgramSettings domain={d.name} server={mail.server} webmail={mail.webmail} />
      )}
      {canManage && (
        <RemoveDomain domain={d} boxes={boxes.length} onChange={onChange} onBack={onBack} />
      )}
    </div>
  );
}

function RemoveDomain({
  domain: d,
  boxes,
  onChange,
  onBack,
}: {
  domain: MailDomain;
  boxes: number;
  onChange: () => Promise<unknown>;
  onBack: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [asking, setAsking] = useState(false);
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(MailService, transport).removeMailDomain({ domainId: d.id }));
      await onChange();
      onBack();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card title="Remove the domain's mail">
      <div className="flex flex-col gap-3">
        <p>
          {boxes > 0 && (
            <strong className="font-medium">
              {boxes === 1
                ? "Its mailbox goes, with all mail in it."
                : `Its ${boxes} mailboxes go, with all mail in them.`}
            </strong>
          )}{" "}
          Its addresses and the records that we keep for its mail go, too. Sites with this domain
          stay as they are.
        </p>
        {asking ? (
          <>
            {boxes > 0 && (
              <Field
                label={`Type ${d.name} to confirm`}
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
              />
            )}
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy}
                disabled={boxes > 0 && typed.trim() !== d.name}
                onClick={() => void remove()}
              >
                Remove the mail of {d.name}
              </Button>
              <Button disabled={busy} onClick={() => setAsking(false)}>
                Keep it
              </Button>
            </div>
          </>
        ) : (
          <div>
            <Button onClick={() => setAsking(true)}>Remove…</Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
