// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Ai, AiProvider, AiService, type Setup } from "@innkeeper/api";
import { Button, Dialog, Notice, Rule } from "@innkeeper/ui";
import { useState } from "react";
import { dollars, providerName } from "../../../lib/ai.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { formatDate } from "../../../lib/format.ts";
import { hasAi, settingNames } from "../../../lib/settings.ts";
import { AiModelForm, TryAi } from "../../ai/AiModel.tsx";
import { AiUsesForm, numbers } from "../../ai/AiUses.tsx";
import { AiFields } from "../Fields.tsx";
import { Change } from "./Change.tsx";

/** Whose language model is asked, or that there is none (ADR-0042). */
export function Provider({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const provider = setup.answers?.ai?.provider;
  const has = hasAi(provider);
  const own = provider === AiProvider.OPENAI_COMPATIBLE;
  const [name] = settingNames.provider;
  return (
    <Rule
      name={name}
      holds={
        !has || provider === undefined
          ? "Nobody's: there is no AI here"
          : own
            ? `One of your own, at ${setup.answers?.ai?.baseUrl}`
            : `One of ${providerName(provider)}, with your own key`
      }
      action={
        canManage && (
          <Change
            setup={setup}
            name={name}
            label={has ? "Change…" : "Choose one…"}
            description="With a provider's key, or a model on a machine of your own, you can ask what is wrong on your servers. It can look, and change nothing. Nothing is sent before somebody asks."
          >
            {(f) => <AiFields {...f} />}
          </Change>
        )
      }
    >
      {has
        ? setup.secrets?.aiKey
          ? "The key is stored encrypted, and is never shown."
          : own
            ? "It asks for no key."
            : "There is no key yet, so it cannot be asked."
        : "Everything works without. With one, you can ask what is wrong on your servers."}
    </Rule>
  );
}

const useAi = () => useQuery(AiService.method.getAi);

/** Which model is asked, what it may cost, and what it sees. */
export function Model({ canManage }: { canManage: boolean }) {
  const { data, error } = useAi();
  const [open, setOpen] = useState(false);
  const ai = data?.ai;
  const [name] = settingNames.model;
  const label = ai?.model ? "Change…" : "Choose a model…";
  return (
    <Rule
      name={name}
      holds={ai ? modelSays(ai) : "…"}
      action={
        canManage &&
        ai && (
          <Button aria-label={`${label} ${name}`} onClick={() => setOpen(true)}>
            {label}
          </Button>
        )
      }
      below={
        error ? (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        ) : ai && !ai.ready ? (
          <Notice tone="info">It is not in use yet: {ai.missing}.</Notice>
        ) : (
          ai && canManage && <TryAi />
        )
      }
    >
      {ai && whatItSees(ai)}
      {ai && (
        <Dialog open={open} onOpenChange={setOpen} keep title={name}>
          <AiModelForm ai={ai} done={() => setOpen(false)} />
        </Dialog>
      )}
    </Rule>
  );
}

const ofOwn = (ai: Ai) => ai.provider === AiProvider.OPENAI_COMPATIBLE;

function modelSays(ai: Ai): string {
  if (!ai.model) return "No model is chosen yet";
  if (ofOwn(ai)) return ai.model;
  return `${ai.model}: ${dollars(ai.spent)} of ${dollars(ai.settings?.monthlyBudget ?? 0n)} this month`;
}

function whatItSees(ai: Ai): string {
  const s = ai.settings;
  return [
    !ofOwn(ai) &&
      ai.model &&
      `A million tokens cost ${dollars(s?.inputPrice ?? 0n)} to read and ${dollars(s?.outputPrice ?? 0n)} to write.`,
    s?.sendPeople
      ? "Email and IP addresses are sent as they are."
      : "Email and IP addresses get other names before anything is sent.",
  ]
    .filter(Boolean)
    .join(" ");
}

/** What the model may do for customers (ADR-0056). */
export function Uses({ canManage }: { canManage: boolean }) {
  const ai = useAi().data?.ai;
  const [open, setOpen] = useState(false);
  const [name] = settingNames.uses;
  if (!ai) return null;
  const uses = ai.uses;
  const does = [
    uses?.atDesk && "It drafts answers to tickets",
    uses?.firstLook && "it says what each new ticket is about",
    uses?.shopNames && "it thinks of names for a domain in the shop",
  ].filter((t): t is string => !!t);
  const all = `${does.slice(0, -1).join(", ")}${does.length > 1 ? ", and " : ""}${does.at(-1) ?? ""}`;
  return (
    <Rule
      name={name}
      holds={does.length === 0 ? "Nothing" : all.charAt(0).toUpperCase() + all.slice(1)}
      action={
        canManage && (
          <Button aria-label={`Change… ${name}`} onClick={() => setOpen(true)}>
            Change…
          </Button>
        )
      }
    >
      {does.length === 0
        ? "It can draft answers to tickets, for a person to read and send, and say in a line what each new ticket is about."
        : [
            uses?.atDesk && "A person reads each draft, changes and sends it.",
            (uses?.firstLook || uses?.shopNames) &&
              !ofOwn(ai) &&
              `What it does by itself has cost ${dollars(ai.spentByItself)} of ${dollars(uses.ownShare)} this month.`,
            uses?.allowedBy &&
              uses.allowedAt &&
              `${uses.allowedBy} confirmed on ${formatDate(uses.allowedAt)} that tickets may go to ${providerName(ai.provider)}.`,
            uses?.atDesk && numbers(ai.drafts),
          ]
            .filter(Boolean)
            .join(" ")}
      <Dialog open={open} onOpenChange={setOpen} keep title={name}>
        <AiUsesForm ai={ai} done={() => setOpen(false)} />
      </Dialog>
    </Rule>
  );
}
