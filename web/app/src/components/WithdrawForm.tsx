// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { WithdrawalService, type WithdrawResponse } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import type { CancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { saveText } from "../lib/saveFile.ts";
import { withdrawWords } from "../lib/withdrawWords.ts";
import { formCard } from "./front/Doorway.tsx";

type Problems = Partial<Record<"name" | "contract" | "email", string>>;

/**
 * Withdraws from a contract for somebody who is not signed in (ADR-0051, decision 28). It asks
 * for the three things that § 356a BGB names, and for nothing else.
 */
export function WithdrawForm({
  language,
  contract = "",
}: {
  language: CancelLanguage;
  /** What is already known, from a link in an email. */
  contract?: string;
}) {
  const client = createClient(WithdrawalService, useTransport());
  const w = withdrawWords[language];
  const [values, setValues] = useState({ name: "", contract, email: "" });
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<WithdrawResponse>();

  const field = (key: keyof typeof values) => ({
    value: values[key],
    error: problems[key],
    onChange: (e: { target: { value: string } }) =>
      setValues((all) => ({ ...all, [key]: e.target.value })),
  });

  async function withdraw(event: FormEvent) {
    event.preventDefault();
    const missing: Problems = {};
    if (!values.name.trim()) missing.name = w.missing.name;
    if (!values.contract.trim()) missing.contract = w.missing.contract;
    if (!/^\S+@\S+$/.test(values.email.trim())) missing.email = w.missing.email;
    setProblems(missing);
    if (Object.keys(missing).length > 0) return;
    setBusy(true);
    setError(undefined);
    try {
      setDone(await client.withdraw({ ...values, language }));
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
    <form onSubmit={withdraw} noValidate aria-label={w.title} className="flex flex-col gap-5">
      <div className={formCard}>
        <Field label={w.name} autoComplete="name" {...field("name")} />
        <Field label={w.contract} hint={w.contractHint} {...field("contract")} />
        <Field
          label={w.email}
          hint={w.emailHint}
          type="email"
          autoComplete="email"
          {...field("email")}
        />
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
