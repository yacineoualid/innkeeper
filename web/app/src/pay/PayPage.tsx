// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Client, Code, ConnectError } from "@connectrpc/connect";
import { type PayService, PayState, type ReadPayPageResponse } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { ThemeToggle } from "../components/ThemeToggle.tsx";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import { appearance, type Elements, loadStripe, type Stripe } from "./stripe.ts";
import { payWords } from "./words.ts";

type Language = "en" | "de";

/** How long to wait before asking again whether it was paid. */
const AGAIN = 1500;
const TIMES = 8;

/** The page on which a bill is paid through a payment service (ADR-0049). */
export function PayPage({
  token,
  back,
  client,
  again = AGAIN,
}: {
  token: string;
  /** The payment service sent them back, after their bank or its own page. */
  back: boolean;
  client: Client<typeof PayService>;
  again?: number;
}) {
  const [page, setPage] = useState<ReadPayPageResponse>();
  const [error, setError] = useState<unknown>();
  const [checking, setChecking] = useState(back);
  // What went wrong; true if nobody said what.
  const [message, setMessage] = useState<string | true>();
  const [trialPaid, setTrialPaid] = useState(false);
  const language: Language =
    page?.language === "de" || (!page && navigator.language.startsWith("de")) ? "de" : "en";
  const w = payWords[language];

  const read = useCallback(async () => {
    try {
      setPage(await client.readPayPage({ token }));
    } catch (e) {
      setError(e);
    }
  }, [client, token]);

  /** Asks what became of it, until it is known. */
  const finish = useCallback(async () => {
    setChecking(true);
    try {
      for (let i = 0; ; i++) {
        const r = await client.finishPaying({ token });
        setTrialPaid(r.trialPaid);
        if (r.trialPaid || r.state !== PayState.OPEN || i === TIMES) {
          if (r.state === PayState.OPEN && !r.trialPaid) setMessage(true);
          break;
        }
        await new Promise((resolve) => setTimeout(resolve, again));
      }
      await read();
    } catch (e) {
      setError(e);
    } finally {
      setChecking(false);
    }
  }, [client, token, read, again]);

  const began = useRef(false);
  useEffect(() => {
    if (began.current) return;
    began.current = true;
    void read();
    if (back) void finish();
  }, [read, finish, back]);

  useEffect(() => {
    document.documentElement.lang = language;
    if (page) document.title = `${w.title(page.number)} – ${page.host}`;
  }, [language, page, w]);

  if (error) {
    const none = error instanceof ConnectError && error.code === Code.NotFound;
    return (
      <Frame title={none ? w.noLink : w.closed}>
        <p className="text-fg-muted">{none ? w.noLinkText : errorMessage(error)}</p>
      </Frame>
    );
  }
  if (!page?.owed) return <Frame title={w.loading} />;
  const sum = moneyText(page.owed, language);
  if (checking) return <Frame host={page.host} title={w.checking} />;
  if (page.state === PayState.SETTLED) {
    return (
      <Frame host={page.host} title={w.paid}>
        <p role="status">{w.paidText(page.number, page.host)}</p>
        <Bills text={w.bills} />
      </Frame>
    );
  }
  if (page.state === PayState.MOVING) {
    return (
      <Frame host={page.host} title={w.moving}>
        <p role="status">
          {w.movingText(
            page.movingSince
              ? timestampDate(page.movingSince).toLocaleDateString(language, { dateStyle: "long" })
              : "",
          )}
        </p>
        <Bills text={w.bills} />
      </Frame>
    );
  }
  return (
    <Frame host={page.host} title={w.title(page.number)}>
      <p className="text-lg">{w.sum(sum, page.host)}</p>
      {page.trial && (
        <Notice tone={trialPaid ? "success" : "warning"}>
          {trialPaid ? w.trialPaid : w.trial}
        </Notice>
      )}
      {page.checkout ? (
        <Checkout
          key={`${page.checkout.amount} ${page.checkout.currency}`}
          page={page}
          sum={sum}
          language={language}
          message={message === true ? w.notPaid : message}
          onStart={async () => {
            setMessage(undefined);
            return (await client.startPaying({ token, owed: page.owed })).forBrowser;
          }}
          onDone={finish}
          onRefused={async (text) => {
            setMessage(text ?? true);
            // So that the host knows why, if somebody asks them.
            await client.finishPaying({ token }).catch(() => undefined);
          }}
          onFailed={(e) => {
            setMessage(errorMessage(e));
            void read();
          }}
        />
      ) : (
        <Notice tone="info">{w.closed}</Notice>
      )}
    </Frame>
  );
}

function Frame({ host, title, children }: { host?: string; title: string; children?: ReactNode }) {
  return (
    <div className="flex min-h-dvh flex-col px-4 py-6">
      <header className="mx-auto flex w-full max-w-md items-center justify-between gap-4">
        <span className="min-w-0 font-semibold break-words">{host}</span>
        <ThemeToggle />
      </header>
      <main className="mx-auto flex w-full max-w-md flex-1 flex-col justify-center py-8">
        <div className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6 shadow-xs sm:p-8">
          <h1 className="text-2xl font-semibold tracking-tight break-words">{title}</h1>
          {children}
        </div>
      </main>
    </div>
  );
}

const Bills = ({ text }: { text: string }) => (
  <p className="text-sm">
    <a href="/panel/bills" className="underline underline-offset-4">
      {text}
    </a>
  </p>
);

/** The fields of the payment service, and the button. */
function Checkout({
  page,
  sum,
  language,
  message,
  onStart,
  onDone,
  onRefused,
  onFailed,
}: {
  page: ReadPayPageResponse;
  sum: string;
  language: Language;
  message?: string;
  /** Gets a payment ready, and returns what the browser needs for it. */
  onStart: () => Promise<string>;
  onDone: () => Promise<void>;
  onRefused: (text?: string) => Promise<void>;
  onFailed: (error: unknown) => void;
}) {
  const w = payWords[language];
  const where = useRef<HTMLDivElement>(null);
  const service = useRef<{ stripe: Stripe; elements: Elements }>(undefined);
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading");
  const [busy, setBusy] = useState(false);
  const { script, key, amount, currency } = page.checkout ?? {};

  useEffect(() => {
    if (!script || !key || !where.current) return;
    const at = where.current;
    let over = false;
    let end = () => {
      over = true;
    };
    loadStripe(script).then(
      (create) => {
        if (over) return;
        const stripe = create(key, { locale: language });
        const elements = stripe.elements({
          mode: "payment",
          amount: Number(amount),
          currency,
          locale: language,
          appearance: appearance(),
        });
        const fields = elements.create("payment");
        fields.on("ready", () => setState("ready"));
        fields.on("loaderror", () => setState("failed"));
        fields.mount(at);
        service.current = { stripe, elements };
        end = () => fields.unmount();
      },
      () => !over && setState("failed"),
    );
    return () => end();
  }, [script, key, amount, currency, language]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!service.current) return;
    const { stripe, elements } = service.current;
    setBusy(true);
    try {
      // It says at the fields what is missing.
      if ((await elements.submit()).error) return;
      const clientSecret = await onStart();
      const { error } = await stripe.confirmPayment({
        elements,
        clientSecret,
        confirmParams: { return_url: location.origin + location.pathname },
        redirect: "if_required",
      });
      if (error) await onRefused(error.message);
      else await onDone();
    } catch (e) {
      onFailed(e);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} noValidate className="flex flex-col gap-4">
      {state === "loading" && <p className="text-fg-muted">{w.loading}</p>}
      {state === "failed" && <Notice tone="danger">{w.noFields}</Notice>}
      <div ref={where} />
      {message && <Notice tone="danger">{message}</Notice>}
      {state === "ready" && (
        <Button type="submit" variant="primary" busy={busy} className="w-full">
          {w.button(sum)}
        </Button>
      )}
      <p className="text-sm text-fg-muted">
        {w.service(page.host)}{" "}
        <a
          href="https://stripe.com/privacy"
          target="_blank"
          rel="noreferrer"
          className="underline underline-offset-4"
        >
          {w.privacy}
        </a>
      </p>
    </form>
  );
}
