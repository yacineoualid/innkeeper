// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Mailbox, type MailFetch, MailFetchState, MailService } from "@innkeeper/api";
import { Button, Checkbox, Field, Notice, SelectField, Spinner } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeFetch, fetchAdvice, fetchGoesOn } from "../../lib/mail.ts";

/** What comes, or came, from a mailbox's place on another server, in a line or two. */
export function FetchLine({ fetch: f }: { fetch: MailFetch }) {
  const { text, tone } = describeFetch(f);
  if (tone === "danger") {
    return (
      <Notice tone="danger" title={`No mail could be fetched from ${f.host}`}>
        {f.problem}
        {f.nextAt && ` It is tried again at ${formatTime(f.nextAt)}.`}
      </Notice>
    );
  }
  return (
    <p className="flex items-center gap-2 text-sm">
      {f.state === MailFetchState.FETCHING && <Spinner />}
      <span className="break-words">{text}</span>
    </p>
  );
}

/** Fetches the mail of a mailbox on another server (ADR-0061, decisions 12 to 17). */
export function MailboxFetch({
  mailbox: m,
  onChange,
  onClose,
}: {
  mailbox: Mailbox;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const f = m.fetch;
  const kept = !!f?.forgetAt;
  const [entering, setEntering] = useState(!kept);
  if (!f || !kept || entering) {
    return (
      <FetchForm
        mailbox={m}
        onChange={onChange}
        onDone={() => setEntering(false)}
        onCancel={kept ? () => setEntering(false) : onClose}
      />
    );
  }
  return <Fetching mailbox={m} fetch={f} onChange={onChange} onEnter={() => setEntering(true)} />;
}

function Fetching({
  mailbox: m,
  fetch: f,
  onChange,
  onEnter,
}: {
  mailbox: Mailbox;
  fetch: MailFetch;
  onChange: () => Promise<unknown>;
  onEnter: () => void;
}) {
  const client = createClient(MailService, useTransport());
  const [busy, setBusy] = useState<"again" | "stop">();
  const [error, setError] = useState<string>();
  const on = fetchGoesOn(f);

  async function run(what: "again" | "stop") {
    setBusy(what);
    setError(undefined);
    try {
      if (what === "again") await client.fetchMailAgain({ mailboxId: m.id });
      else await client.stopFetchingMail({ mailboxId: m.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-4">
      <p>
        {f.hourly ? "What is new is fetched each hour" : "It can be fetched again"} until{" "}
        {formatTime(f.forgetAt)}, from {f.username} at {f.host}. Then Innkeeper forgets the password
        for it. What came stays in any case.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        {!on && (
          <Button variant="primary" busy={busy === "again"} onClick={() => void run("again")}>
            Fetch what is new now
          </Button>
        )}
        <Button disabled={!!busy} onClick={onEnter}>
          Enter it anew
        </Button>
        <Button busy={busy === "stop"} onClick={() => void run("stop")}>
          {on ? "Stop it, and forget the password" : "Forget the password"}
        </Button>
      </div>
    </div>
  );
}

function FetchForm({
  mailbox: m,
  onChange,
  onDone,
  onCancel,
}: {
  mailbox: Mailbox;
  onChange: () => Promise<unknown>;
  onDone: () => void;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const [host, setHost] = useState(m.fetch?.host ?? "");
  const [port, setPort] = useState(m.fetch?.port || 993);
  const [username, setUsername] = useState(m.fetch?.username || m.address);
  const [password, setPassword] = useState("");
  const [hourly, setHourly] = useState(true);
  const [problems, setProblems] = useState<{ host?: string; password?: string }>({});
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const advice = fetchAdvice(host);

  async function begin(e: FormEvent) {
    e.preventDefault();
    const found = {
      host: host.trim() ? undefined : "Enter the server's name, such as mail.example.com.",
      password: password ? undefined : "Enter the password that the mailbox has there.",
    };
    setProblems(found);
    setError(undefined);
    if (found.host || found.password) return;
    setBusy(true);
    try {
      await createClient(MailService, transport).fetchMail({
        mailboxId: m.id,
        host: host.trim(),
        port,
        username: username.trim(),
        password,
        hourly,
      });
      await onChange();
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`Fetch mail into ${m.address}`}
      noValidate
      onSubmit={(e) => void begin(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <h4 className="font-medium">Fetch mail from another server</h4>
      <p className="text-sm text-fg-muted">
        All folders come, with what was read and answered. As long as nobody uses the mailbox here,
        it becomes what the old one is. After that, new messages are added, and nothing here is
        changed. Nothing changes on the old server.
      </p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="The old server"
          value={host}
          onChange={(e) => setHost(e.target.value)}
          hint="Its IMAP server, as in your mail program, such as mail.example.com."
          error={problems.host}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          inputMode="url"
        />
        <SelectField
          label="Encryption"
          value={port}
          onChange={(e) => setPort(Number(e.target.value))}
        >
          <option value={993}>SSL/TLS, port 993</option>
          <option value={143}>STARTTLS, port 143</option>
        </SelectField>
        <Field
          label="User name there"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          hint="Mostly the whole address."
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Password there"
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          error={problems.password}
          autoComplete="off"
        />
      </div>
      {advice && (
        <Notice tone={advice.tone}>
          {advice.text}{" "}
          {advice.link && (
            <a
              href={advice.link.href}
              target="_blank"
              rel="noopener noreferrer"
              className="underline underline-offset-4"
            >
              {advice.link.text}
            </a>
          )}
        </Notice>
      )}
      <Checkbox
        label="Fetch what is new each hour, for 14 days"
        hint="For the days in which mail still arrives at the old server. Innkeeper keeps the password for that long, encrypted."
        checked={hourly}
        onChange={(e) => setHourly(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Fetch the mail
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
