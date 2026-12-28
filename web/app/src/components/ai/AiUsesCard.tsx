// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Ai, type AiDraftNumbers, AiProvider, AiService } from "@innkeeper/api";
import {
  Button,
  Card,
  Checkbox,
  Field,
  Notice,
  PrimaryButton,
  Switch,
  TextArea,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { amountText, dollars, parseAmount, providerName } from "../../lib/ai.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** What the model may do for customers (ADR-0056). Nothing without a provider. */
export function AiUsesCard({ canManage }: { canManage: boolean }) {
  const ai = useQuery(AiService.method.getAi).data?.ai;
  const [editing, setEditing] = useState(false);
  if (!ai || ai.provider === AiProvider.NONE || ai.provider === AiProvider.UNSPECIFIED) return null;
  return (
    <Card title="AI for your customers">
      {editing ? (
        <Edit ai={ai} done={() => setEditing(false)} />
      ) : (
        <div className="flex flex-col gap-3">
          <Summary ai={ai} />
          {canManage && (
            <div>
              <Button onClick={() => setEditing(true)} aria-label="Change what the AI may do">
                Change
              </Button>
            </div>
          )}
        </div>
      )}
    </Card>
  );
}

function Summary({ ai }: { ai: Ai }) {
  const uses = ai.uses;
  if (!uses?.atDesk && !uses?.firstLook && !uses?.shopNames)
    return (
      <p className="text-sm">
        It is off. A language model can draft answers to tickets, for a person to read and send, and
        say in a line what each new ticket is about.
      </p>
    );
  const own = ai.provider === AiProvider.OPENAI_COMPATIBLE;
  return (
    <div className="flex flex-col gap-2 text-sm">
      {uses.atDesk && <p>It drafts answers to tickets. A person reads, changes and sends them.</p>}
      {uses.firstLook && <p>It reads each new ticket, and says in a line what it is about.</p>}
      {uses.shopNames && <p>It thinks of names for a domain, for visitors of your shop.</p>}
      {(uses.firstLook || uses.shopNames) && !own && (
        <p>
          What it does by itself has cost {dollars(ai.spentByItself)} of {dollars(uses.ownShare)}{" "}
          this month.
        </p>
      )}
      {uses.allowedBy && uses.allowedAt && (
        <p className="text-fg-muted">
          {uses.allowedBy} confirmed on {formatTime(uses.allowedAt)} that tickets may go to{" "}
          {providerName(ai.provider)}.
        </p>
      )}
      {uses.atDesk && <p>{numbers(ai.drafts)}</p>}
    </div>
  );
}

/** What became of the drafts, as a sentence. */
export function numbers(d: AiDraftNumbers | undefined): string {
  const all =
    (d?.asItWas ?? 0) + (d?.changedALittle ?? 0) + (d?.changedALot ?? 0) + (d?.notUsed ?? 0);
  if (!d || all === 0) return "There are no drafts yet that somebody answered with.";
  return `Of ${all} ${all === 1 ? "draft" : "drafts"} since the beginning of the month before last, ${d.asItWas} went out as they were, ${d.changedALittle} with small changes and ${d.changedALot} with large ones. ${d.notUsed} were not used.`;
}

function Edit({ ai, done }: { ai: Ai; done: () => void }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const uses = ai.uses;
  const [atDesk, setAtDesk] = useState(uses?.atDesk ?? false);
  const [firstLook, setFirstLook] = useState(uses?.firstLook ?? false);
  const [shopNames, setShopNames] = useState(uses?.shopNames ?? false);
  const [share, setShare] = useState(amountText(uses?.ownShare ?? 0n));
  const [writing, setWriting] = useState(uses?.writing ?? "");
  const [contract, setContract] = useState(false);
  const [notice, setNotice] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const provider = providerName(ai.provider);
  const own = ai.provider === AiProvider.OPENAI_COMPATIBLE;
  const asks = (atDesk || firstLook) && !uses?.allowedAt;
  const ownShare = parseAmount(share);
  const itself = (firstLook || shopNames) && !own;

  async function save(event: FormEvent) {
    event.preventDefault();
    if (itself && ownShare === undefined) return setError("Enter an amount in dollars, such as 3.");
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() =>
        createClient(AiService, transport).setAiUses({
          uses: {
            atDesk,
            firstLook,
            shopNames,
            ownShare: (itself ? ownShare : uses?.ownShare) ?? 0n,
            writing,
          },
          contract,
          privacyNotice: notice,
        }),
      );
      await queries.invalidateQueries();
      done();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form aria-label="AI for your customers" onSubmit={save} className="flex flex-col gap-4">
      <Switch
        label="Draft answers to tickets"
        hint="Whoever answers a ticket has a button for it. A person reads each draft, and sends it. The model sees what the customer could see in their own panel, and nothing of others."
        checked={atDesk}
        onChange={setAtDesk}
      />
      <Switch
        label="Read each new ticket"
        hint="The list then says in a line what each is about, and in which language. The order of the list stays, and nothing is put aside."
        checked={firstLook}
        onChange={setFirstLook}
      />
      <Switch
        label="Think of names for a domain in the shop"
        hint="For visitors who have none yet and say in a few words what their site is about. They see only names that are free. Nobody writes down what they said."
        checked={shopNames}
        onChange={setShopNames}
      />
      {itself && (
        <Field
          label="What it may spend by itself in a month, in $"
          hint="It is part of the budget above. So strangers cannot use up what your staff need."
          inputMode="decimal"
          className="sm:max-w-60"
          value={share}
          onChange={(e) => setShare(e.target.value)}
        />
      )}
      {asks && (
        <fieldset className="flex flex-col gap-3 rounded-lg border border-line bg-canvas p-4">
          <legend className="px-1 text-sm font-medium">
            What your customers write then goes to {own ? "your own model" : provider}
          </legend>
          <Checkbox
            label={
              own
                ? "The model runs on a machine of mine, or I have a contract about my customers' data with whoever runs it"
                : `I have a contract with ${provider} about the data of my customers`
            }
            required
            checked={contract}
            onChange={(e) => setContract(e.target.checked)}
          />
          <Checkbox
            label={
              own
                ? "My privacy notice says that a language model reads what people write to the support"
                : `My privacy notice says that ${provider} gets what people write to the support`
            }
            required
            checked={notice}
            onChange={(e) => setNotice(e.target.checked)}
          />
          <p className="text-sm text-fg-muted">
            Passwords and keys are taken out before
            {ai.settings?.sendPeople
              ? "."
              : ", and names, email and IP addresses of people are replaced."}{" "}
            What was sent is kept here for 90 days, or until the ticket is deleted.
          </p>
        </fieldset>
      )}
      {atDesk && (
        <TextArea
          label="How you write to customers"
          hint="How you greet them, whether you say “du”, and what you never promise. The model keeps to it."
          rows={4}
          maxLength={2000}
          value={writing}
          onChange={(e) => setWriting(e.target.value)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex gap-3">
        <PrimaryButton busy={busy}>Save</PrimaryButton>
        <Button onClick={done} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
