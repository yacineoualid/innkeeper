// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { CancellationService, type CancelResponse } from "@innkeeper/api";
import { Button, ChoiceGroup, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { dayOf } from "../lib/billing.ts";
import { type CancelLanguage, cancelWords } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { saveText } from "../lib/saveFile.ts";
import { formCard } from "./front/Doorway.tsx";

type Problems = Partial<Record<"name" | "contract" | "email" | "reason" | "day", string>>;

/**
 * Ends a contract for somebody who is not signed in (ADR-0048, decision 13). It asks for the
 * five things that § 312k BGB names, and for nothing else.
 */
export function CancelForm({ language }: { language: CancelLanguage }) {
  const client = createClient(CancellationService, useTransport());
  const w = cancelWords[language];
  const [kind, setKind] = useState<"ordinary" | "extraordinary">("ordinary");
  const [when, setWhen] = useState<"soon" | "day">("soon");
  const [values, setValues] = useState({
    reason: "",
    name: "",
    identity: "",
    contract: "",
    day: "",
    email: "",
  });
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<CancelResponse>();

  const field = (key: keyof typeof values) => ({
    value: values[key],
    onChange: (e: { target: { value: string } }) =>
      setValues((all) => ({ ...all, [key]: e.target.value })),
  });

  async function cancel(event: FormEvent) {
    event.preventDefault();
    const day = when === "day" ? dayOf(values.day) : undefined;
    const missing: Problems = {};
    if (!values.name.trim()) missing.name = w.missing.name;
    if (!values.contract.trim()) missing.contract = w.missing.contract;
    if (!/^\S+@\S+$/.test(values.email.trim())) missing.email = w.missing.email;
    if (kind === "extraordinary" && !values.reason.trim()) missing.reason = w.missing.reason;
    if (when === "day" && !day) missing.day = w.missing.day;
    setProblems(missing);
    if (Object.keys(missing).length > 0) return;
    setBusy(true);
    setError(undefined);
    try {
      setDone(
        await client.cancel({
          extraordinary: kind === "extraordinary",
          reason: values.reason,
          name: values.name,
          identity: values.identity,
          contract: values.contract,
          email: values.email,
          endsOn: day && timestampFromDate(day),
          language,
        }),
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (done) {
    return (
      <div className={formCard}>
        <Notice tone="success" title={w.done}>
          {done.emailed ? w.doneEmailed(values.email.trim()) : w.doneNotEmailed}
        </Notice>
        <pre className="overflow-x-auto rounded-lg border border-line p-3 text-sm whitespace-pre-wrap">
          {done.text}
        </pre>
        <div>
          <Button size="md" onClick={() => saveText(w.fileName, done.text)}>
            {w.save}
          </Button>
        </div>
      </div>
    );
  }
  return (
    <form onSubmit={cancel} noValidate aria-label={w.title} className="flex flex-col gap-5">
      <div className={formCard}>
        <Field label={w.name} autoComplete="name" error={problems.name} {...field("name")} />
        <Field label={w.identity} hint={w.identityHint} {...field("identity")} />
        <Field
          label={w.email}
          hint={w.emailHint}
          type="email"
          autoComplete="email"
          error={problems.email}
          {...field("email")}
        />
        <Field
          label={w.contract}
          hint={w.contractHint}
          error={problems.contract}
          {...field("contract")}
        />
        <ChoiceGroup
          legend={w.when}
          name="when"
          layout="grid"
          value={when}
          onChange={setWhen}
          choices={[
            { value: "soon", label: w.soon },
            { value: "day", label: w.onDay },
          ]}
        />
        {when === "day" && (
          <Field label={w.day} type="date" error={problems.day} {...field("day")} />
        )}
        <ChoiceGroup
          legend={w.kind}
          name="kind"
          layout="grid"
          value={kind}
          onChange={setKind}
          choices={[
            { value: "ordinary", label: w.ordinary, hint: w.ordinaryHint },
            { value: "extraordinary", label: w.extraordinary, hint: w.extraordinaryHint },
          ]}
        />
        {kind === "extraordinary" && (
          <TextArea label={w.reason} rows={3} error={problems.reason} {...field("reason")} />
        )}
      </div>
      {error && (
        <Notice tone="danger" title={w.failed}>
          {error}
        </Notice>
      )}
      <Button type="submit" variant="primary" size="lg" busy={busy} className="min-h-14 w-full">
        {w.button}
      </Button>
    </form>
  );
}
