// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type ReadReportPageResponse,
  ReportKind,
  ReportPageService,
  type SendReportResponse,
} from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import type { CancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import {
  type ReportKindChoice,
  type ReportWords,
  reportKinds,
  reportWords,
} from "../lib/reportWords.ts";
import { saveText } from "../lib/saveFile.ts";
import { formCard } from "./front/Doorway.tsx";

type Problems = Partial<ReportWords["missing"]>;

const empty = {
  addresses: "",
  why: "",
  name: "",
  email: "",
  work: "",
  postal: "",
  phone: "",
  signature: "",
};

/**
 * Takes a report from anybody about something that is hosted here (ADR-0052, decision 21). It asks
 * for what article 16 of the Digital Services Act has, and for copyright in the USA, for what the
 * law there wants. A name and an email address are never needed otherwise.
 */
export function ReportForm({
  language,
  usa,
  address = "",
}: {
  language: CancelLanguage;
  usa: boolean;
  /** Where somebody comes from who has it in the link. */
  address?: string;
}) {
  const client = createClient(ReportPageService, useTransport());
  const w = reportWords[language];
  const [kind, setKind] = useState<ReportKindChoice | ReportKind.UNSPECIFIED>(
    ReportKind.UNSPECIFIED,
  );
  const [values, setValues] = useState({ ...empty, addresses: address });
  const [believes, setBelieves] = useState(false);
  const [notAllowed, setNotAllowed] = useState(false);
  const [mayAct, setMayAct] = useState(false);
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<SendReportResponse>();
  const claims = usa && kind === ReportKind.COPYRIGHT;

  const field = (key: keyof typeof values) => ({
    value: values[key],
    onChange: (e: { target: { value: string } }) =>
      setValues((all) => ({ ...all, [key]: e.target.value })),
  });

  async function send(event: FormEvent) {
    event.preventDefault();
    const addresses = values.addresses
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);
    const email = values.email.trim();
    const missing: Problems = {};
    if (!kind) missing.kind = w.missing.kind;
    if (addresses.length === 0) missing.where = w.missing.where;
    if (values.why.trim().length < 10) missing.why = w.missing.why;
    if (email ? !/^\S+@\S+$/.test(email) : claims) missing.email = w.missing.email;
    if (!believes) missing.believes = w.missing.believes;
    if (claims) {
      for (const k of ["work", "postal", "phone", "signature"] as const) {
        if (!values[k].trim()) missing[k] = w.missing[k];
      }
      if (!notAllowed) missing.notAllowed = w.missing.notAllowed;
      if (!mayAct) missing.mayAct = w.missing.mayAct;
    }
    setProblems(missing);
    if (Object.keys(missing).length > 0) return;
    setBusy(true);
    setError(undefined);
    try {
      setDone(
        await client.sendReport({
          kind,
          addresses,
          why: values.why,
          name: values.name,
          email,
          believes,
          language,
          copyright: claims
            ? {
                work: values.work,
                address: values.postal,
                phone: values.phone,
                notAllowed,
                mayAct,
                signature: values.signature,
              }
            : undefined,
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
        <Notice tone="success" title={w.done(done.number)}>
          {done.emailed ? w.doneEmailed(values.email.trim()) : w.doneNotEmailed}
        </Notice>
        <pre className="overflow-x-auto rounded-md border border-line p-3 text-sm break-words whitespace-pre-wrap">
          {done.text}
        </pre>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => saveText(w.fileName, done.text)}>{w.save}</Button>
          <Button
            onClick={() => {
              setDone(undefined);
              setKind(ReportKind.UNSPECIFIED);
              setValues((v) => ({ ...empty, name: v.name, email: v.email }));
              setBelieves(false);
              setNotAllowed(false);
              setMayAct(false);
            }}
          >
            {w.another}
          </Button>
        </div>
      </div>
    );
  }
  return (
    <form onSubmit={send} noValidate aria-label={w.title} className="flex flex-col gap-5">
      <div className={formCard}>
        <div className="flex flex-col gap-1">
          <ChoiceGroup
            legend={w.kind}
            name="kind"
            value={kind}
            onChange={setKind}
            choices={reportKinds.map((k) => ({ value: k, ...w.kinds[k] }))}
          />
          {problems.kind && (
            <p role="alert" className="text-sm text-danger-fg">
              {problems.kind}
            </p>
          )}
        </div>
        {kind === ReportKind.CHILD_ABUSE && (
          <Notice tone="warning">
            {w.abuse} {w.abuseHotline}:{" "}
            <a
              href="https://www.inhope.org/EN#hotlineReferral"
              rel="noreferrer"
              className="underline underline-offset-4"
            >
              inhope.org
            </a>
          </Notice>
        )}
        <TextArea
          label={w.where}
          hint={w.whereHint}
          rows={3}
          error={problems.where}
          spellCheck={false}
          {...field("addresses")}
        />
        <TextArea
          label={w.why}
          hint={w.whyHint}
          rows={5}
          maxLength={5000}
          error={problems.why}
          {...field("why")}
        />
        {claims && (
          <>
            <Field label={w.work} hint={w.workHint} error={problems.work} {...field("work")} />
            <TextArea
              label={w.postal}
              rows={2}
              autoComplete="street-address"
              error={problems.postal}
              {...field("postal")}
            />
            <Field
              label={w.phone}
              type="tel"
              autoComplete="tel"
              error={problems.phone}
              {...field("phone")}
            />
          </>
        )}
        <Field label={w.name} hint={w.nameHint} autoComplete="name" {...field("name")} />
        <Field
          label={w.email}
          hint={w.emailHint}
          type="email"
          autoComplete="email"
          error={problems.email}
          {...field("email")}
        />
        {claims && (
          <>
            <Checkbox
              label={w.notAllowed}
              checked={notAllowed}
              error={problems.notAllowed}
              onChange={(e) => setNotAllowed(e.target.checked)}
            />
            <Checkbox
              label={w.mayAct}
              checked={mayAct}
              error={problems.mayAct}
              onChange={(e) => setMayAct(e.target.checked)}
            />
            <Field label={w.signature} error={problems.signature} {...field("signature")} />
          </>
        )}
        <Checkbox
          label={w.believes}
          checked={believes}
          error={problems.believes}
          onChange={(e) => setBelieves(e.target.checked)}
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

/** Where the host is reached besides (articles 11 and 12 of the Digital Services Act). */
export function ReportContactList({
  page,
  language,
}: {
  page: ReadReportPageResponse;
  language: CancelLanguage;
}) {
  const w = reportWords[language];
  const c = page.contacts;
  if (!c || !(c.customersEmail || c.authoritiesEmail || c.copyrightAgent)) return null;
  const names = new Intl.DisplayNames([language], { type: "language" });
  const spoken = new Intl.ListFormat([language]).format(
    c.authoritiesLanguages.map((l) => names.of(l) ?? l),
  );
  const agent = c.copyrightAgent;
  const email = (to: string) => (
    <a href={`mailto:${to}`} className="break-all underline underline-offset-4">
      {to}
    </a>
  );
  return (
    <section aria-label={w.reach} className="flex flex-col gap-2 border-t border-line pt-5 text-sm">
      <h2 className="font-medium">{w.reach}</h2>
      <dl className="flex flex-col gap-2">
        {c.customersEmail && (
          <div>
            <dt className="text-fg-muted">{w.customers}</dt>
            <dd>{email(c.customersEmail)}</dd>
          </div>
        )}
        {c.authoritiesEmail && (
          <div>
            <dt className="text-fg-muted">{w.authorities}</dt>
            <dd>
              {email(c.authoritiesEmail)}, {w.languages} {spoken}
            </dd>
          </div>
        )}
        {agent && (
          <div>
            <dt className="text-fg-muted">{w.agent}</dt>
            <dd className="whitespace-pre-line">
              {[agent.name, ...agent.address, agent.phone].join("\n")}
              {"\n"}
              {email(agent.email)}
            </dd>
          </div>
        )}
      </dl>
    </section>
  );
}
