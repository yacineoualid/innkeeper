// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { RecoveryService } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { KeyRound, Lock, Mail } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { formatTime } from "../lib/format.ts";
import type { FrontLanguage } from "../lib/frontWords.ts";
import { wayInWords } from "../lib/wayInWords.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";
import { useFoot } from "./AuthLayout.tsx";
import { Doorway, formCard } from "./front/Doorway.tsx";

/** Adds a new passkey with a recovery link, then calls onRecovered. Without one, it asks for a link. */
export function RecoverForm({
  token,
  language = "en",
  onRecovered,
}: {
  token: string;
  language?: FrontLanguage;
  onRecovered: () => void;
}) {
  const w = wayInWords[language];
  const transport = useTransport();
  // Once used, the link is not asked about again: that counts as a wrong one.
  const [used, setUsed] = useState(false);
  const recovery = useQuery(
    RecoveryService.method.getRecovery,
    { token },
    { enabled: token !== "" && !used },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  if (!token) return <AskForLink language={language} />;
  if (recovery.isPending) return <Doorway title={w.moment} />;
  if (recovery.error) {
    return (
      <Doorway title={w.lostTitle}>
        <Notice tone="danger">{errorMessage(recovery.error)}</Notice>
      </Doorway>
    );
  }

  async function recover(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(RecoveryService, transport);
      const begin = await client.beginRecovery({ token });
      const credentialJson = await createPasskey(begin.creationOptionsJson);
      await client.finishRecovery({ ceremonyId: begin.ceremonyId, credentialJson });
      setUsed(true);
      onRecovered();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const { name, email, expiresAt } = recovery.data;
  return (
    <Doorway title={w.newTitle} intro={w.newText(name, email)}>
      <form onSubmit={recover} className="flex flex-col gap-5">
        <p className="flex gap-3.5 rounded-2xl border border-line bg-surface p-5">
          <Lock aria-hidden size={19} className="mt-0.5 shrink-0 text-primary-fg" />
          {w.newOut}
        </p>
        {!supported && <Notice tone="warning">{w.unsupported}</Notice>}
        {error && <Notice tone="danger">{error}</Notice>}
        <Button
          type="submit"
          variant="primary"
          size="lg"
          busy={busy}
          disabled={!supported}
          className="min-h-14 w-full gap-3"
        >
          {!busy && <KeyRound aria-hidden size={18} />}
          {w.newButton}
        </Button>
        <p className="text-center text-sm text-fg-muted">{w.newUntil(formatTime(expiresAt))}</p>
      </form>
    </Doorway>
  );
}

/** Asks for a link by email, where emails can be sent, and says how staff get one. */
function AskForLink({ language }: { language: FrontLanguage }) {
  const w = wayInWords[language];
  const transport = useTransport();
  const { foot } = useFoot(language);
  const options = useQuery(RecoveryService.method.getRecoveryOptions);
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [asked, setAsked] = useState<string>();

  async function ask(event?: FormEvent) {
    event?.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(RecoveryService, transport).requestRecovery({ email });
      setAsked(email.trim());
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (options.isPending) return <Doorway title={w.moment} />;
  if (options.error) {
    return (
      <Doorway title={w.lostTitle}>
        <Notice tone="danger">{errorMessage(options.error)}</Notice>
      </Doorway>
    );
  }
  if (asked) {
    return (
      <Doorway
        title={w.sent}
        intro={
          <p role="status">
            {w.sentTo[0]}
            <strong className="font-semibold break-all text-fg">{asked}</strong>
            {w.sentTo[1]}
          </p>
        }
      >
        <ul className={`${formCard} gap-3`}>
          <li className="flex gap-3.5">
            <Mail aria-hidden size={19} className="mt-0.5 shrink-0 text-primary-fg" />
            {w.sentOnce}
          </li>
          <li className="flex gap-3.5">
            <Lock aria-hidden size={19} className="mt-0.5 shrink-0 text-primary-fg" />
            {w.sentOut}
          </li>
        </ul>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="grid gap-3 sm:grid-cols-2">
          <Button size="lg" busy={busy} onClick={() => void ask()}>
            {w.again}
          </Button>
          <Button
            size="lg"
            onClick={() => {
              setAsked(undefined);
              setEmail("");
            }}
          >
            {w.another}
          </Button>
        </div>
        <p className="text-center text-sm text-fg-muted">{w.nothing(foot?.helpEmail ?? "")}</p>
      </Doorway>
    );
  }
  return (
    <Doorway title={w.lostTitle} intro={options.data.emails ? w.lostText : w.noEmails}>
      {options.data.emails && (
        <form onSubmit={ask} className="flex flex-col gap-5">
          <Field
            label={w.email}
            type="email"
            required
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <Button type="submit" variant="primary" size="lg" busy={busy} className="min-h-14 w-full">
            {w.send}
          </Button>
        </form>
      )}
      <details className="border-t border-line pt-4 text-sm">
        <summary className="cursor-pointer font-medium">{w.ifYouRun}</summary>
        <div className="mt-2 flex flex-col gap-2">
          <p>{w.ifYouRunText}</p>
          <pre className="overflow-x-auto rounded-lg border border-line bg-surface px-3 py-2 font-mono text-xs">
            sudo -u innkeeper innkeeper-core recovery-url --email you@example.com
          </pre>
        </div>
      </details>
    </Doorway>
  );
}
