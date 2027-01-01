// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Ai, type AiModel, AiProvider, AiService } from "@innkeeper/api";
import { Button, Field, Notice, PrimaryButton, SelectField, Switch } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { amountText, dollars, parseAmount, pricePage, providerName } from "../../lib/ai.ts";
import { errorMessage } from "../../lib/errors.ts";
import { settingNames } from "../../lib/settings.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Asks the model for a word, and says how long that took and what it cost. */
export function TryAi() {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<string>();
  const [error, setError] = useState<string>();
  async function run() {
    setBusy(true);
    setSaid(undefined);
    setError(undefined);
    try {
      const r = await createClient(AiService, transport).tryAi({});
      const cost = r.cost > 0n ? `, for ${dollars(r.cost)}` : "";
      setSaid(
        `It answered after ${(r.milliseconds / 1000).toFixed(1)} seconds${cost}: ${r.answer}`,
      );
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Button size="sm" busy={busy} onClick={() => void run()}>
        Try it
      </Button>
      <div role="status" className="min-w-0 flex-1 break-words">
        {said}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** Which model to ask, and what it may cost (ADR-0042). */
export function AiModelForm({ ai, done }: { ai: Ai; done: () => void }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const own = ai.provider === AiProvider.OPENAI_COMPATIBLE;
  const price = (n: bigint | undefined) => (n ? amountText(n) : "");
  const [model, setModel] = useState(ai.model);
  const [input, setInput] = useState(price(ai.settings?.inputPrice));
  const [output, setOutput] = useState(price(ai.settings?.outputPrice));
  const [budget, setBudget] = useState(amountText(ai.settings?.monthlyBudget ?? 0n));
  const [people, setPeople] = useState(ai.settings?.sendPeople ?? false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [checked, setChecked] = useState(false);
  // A method that asks the provider is no query for the browser's memory.
  const models = useQuery(AiService.method.listModels, {}, { staleTime: 60_000 });

  const amounts = own
    ? { inputPrice: 0n, outputPrice: 0n, monthlyBudget: ai.settings?.monthlyBudget ?? 0n }
    : {
        inputPrice: parseAmount(input),
        outputPrice: parseAmount(output),
        monthlyBudget: parseAmount(budget),
      };
  const wrong = (n: bigint | undefined, zero = false) =>
    checked && (n === undefined || (!zero && n === 0n))
      ? "Enter an amount in dollars, such as 2.50."
      : undefined;

  async function save(event: FormEvent) {
    event.preventDefault();
    setChecked(true);
    const { inputPrice, outputPrice, monthlyBudget } = amounts;
    if (inputPrice === undefined || outputPrice === undefined || monthlyBudget === undefined)
      return;
    if (!own && (inputPrice === 0n || outputPrice === 0n)) return;
    setBusy(true);
    setError(undefined);
    try {
      const settings = { inputPrice, outputPrice, monthlyBudget, sendPeople: people };
      await stepUp(() => createClient(AiService, transport).setAi({ model, settings }));
      await queries.invalidateQueries();
      done();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const page = pricePage(ai.provider);
  return (
    <form aria-label={settingNames.model[0]} onSubmit={save} className="flex flex-col gap-4">
      {models.error && <Notice tone="danger">{errorMessage(models.error)}</Notice>}
      <SelectField
        label="Model"
        value={model}
        onChange={(e) => setModel(e.target.value)}
        disabled={!models.data}
        hint={
          models.data || models.error
            ? "The newest are first. A larger one finds more, and costs more."
            : `Asking ${providerName(ai.provider)}…`
        }
      >
        <option value="" disabled>
          Choose…
        </option>
        {withChosen(models.data?.models ?? [], model).map((m) => (
          <option key={m.id} value={m.id}>
            {m.name}
          </option>
        ))}
      </SelectField>
      {!own && (
        <>
          <p className="text-sm text-fg-muted">
            {providerName(ai.provider)} says what a model costs only on{" "}
            {page ? (
              <a
                href={page}
                target="_blank"
                rel="noreferrer"
                className="underline underline-offset-4"
              >
                its page of prices
              </a>
            ) : (
              "its page of prices"
            )}
            . Copy the two numbers from there: the budget counts with them.
          </p>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field
              label="A million tokens read, in $"
              inputMode="decimal"
              value={input}
              onChange={(e) => setInput(e.target.value)}
              error={wrong(amounts.inputPrice)}
            />
            <Field
              label="A million tokens written, in $"
              inputMode="decimal"
              value={output}
              onChange={(e) => setOutput(e.target.value)}
              error={wrong(amounts.outputPrice)}
            />
            <Field
              label="Budget for a month, in $"
              inputMode="decimal"
              value={budget}
              onChange={(e) => setBudget(e.target.value)}
              error={wrong(amounts.monthlyBudget, true)}
              hint="When it is used up, nothing is asked until the next month."
            />
          </div>
        </>
      )}
      <Switch
        label="Send email and IP addresses as they are"
        hint="Otherwise visitors of your sites, and everybody else, get other names before anything is sent. The answers have the right ones."
        checked={people}
        onChange={setPeople}
      />
      {!own && (
        <p className="text-sm text-fg-muted">
          Read in the provider's terms how long it keeps what it gets, and whether it learns from
          it. Some of the newest models can only be used if it is kept for some weeks.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex justify-end gap-2">
        <Button onClick={done} disabled={busy}>
          Cancel
        </Button>
        <PrimaryButton busy={busy} disabled={model === ""}>
          Save
        </PrimaryButton>
      </div>
    </form>
  );
}

/** The list, with the chosen model also if the provider does not list it any more. */
function withChosen(models: AiModel[], chosen: string): Pick<AiModel, "id" | "name">[] {
  if (!chosen || models.some((m) => m.id === chosen)) return models;
  return [{ id: chosen, name: chosen }, ...models];
}
