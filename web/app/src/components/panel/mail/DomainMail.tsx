// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type ListMailResponse, type MailDomain, MailService } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, PageHead } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { describeMailState, describeMailUse } from "../../../lib/mail.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { useStepUp } from "../../StepUp.tsx";
import { MailRecords } from "../MailRecords.tsx";
import { MailReports } from "../MailReports.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { ShowDomain } from "../ShowDomain.tsx";
import { TheRest } from "./OneAddress.tsx";
import { ProgramSettings } from "./ProgramSettings.tsx";

/** All about the mail of one domain: where it goes, who sends in its name, and what is not under an address (ADR-0037). */
export function DomainMail({
  domain: d,
  mail,
  canManage,
  onChange,
  onRemoved,
}: {
  domain: MailDomain;
  mail: ListMailResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onRemoved: () => void;
}) {
  const staff = isStaff(useCurrentUser().data);
  const use = describeMailUse(d.use);
  const state = describeMailState(d.state);
  const boxes = mail.mailboxes.filter((m) => m.domainId === d.id).length;
  return (
    <>
      <PageHead
        title={d.name}
        back={
          <SectionLink projectId={d.projectId} section="email">
            Email
          </SectionLink>
        }
        status={
          <>
            <Badge tone={use.tone}>{use.label}</Badge>
            {!d.proof && state.tone !== "success" && <Badge tone={state.tone}>{state.label}</Badge>}
          </>
        }
      >
        Where its mail goes, and who sends in its name.
      </PageHead>
      {staff && d.message && <Notice tone="danger">{d.message}</Notice>}
      {/* Until then, no other record is of any use. */}
      {d.proof ? (
        <ShowDomain
          proof={d.proof}
          projectId={d.projectId}
          what="It has no mail here until you show that it is yours"
          canManage={canManage}
          onChange={onChange}
        />
      ) : (
        <MailRecords domain={d} canManage={canManage} onChange={onChange} />
      )}
      <Card title="What is under no address">
        <TheRest domain={d} mail={mail} canManage={canManage} onChange={onChange} />
      </Card>
      <MailReports domain={d} canManage={canManage} onChange={onChange} />
      {boxes > 0 && (
        <Card
          title={
            mail.webmail ? "Webmail, and settings for mail programs" : "Settings for mail programs"
          }
        >
          <ProgramSettings domain={d.name} server={mail.server} webmail={mail.webmail} />
        </Card>
      )}
      {canManage && (
        <RemoveDomain domain={d} boxes={boxes} onChange={onChange} onBack={onRemoved} />
      )}
    </>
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
      onBack();
      await onChange();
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
