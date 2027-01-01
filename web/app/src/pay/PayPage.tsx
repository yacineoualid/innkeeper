// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Client, Code, ConnectError } from "@connectrpc/connect";
import {
  FootSchema,
  type PayService,
  PayState,
  type ReadPayPageResponse,
  type StartPayingResponse,
} from "@innkeeper/api";
import { Button, Checkbox, Notice } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { Front } from "../components/front/Front.tsx";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import { wayName } from "../lib/ways.ts";
import { appearance, type Elements, loadStripe, type Stripe } from "./stripe.ts";
import { payWords } from "./words.ts";

type Language = "en" | "de";

/** How long to wait before asking again whether it was paid. */
const AGAIN = 1500;
const TIMES = 8;

/**
 * The page on which a bill is paid through a payment service, or a way to pay is kept for the
 * next ones (ADR-0049).
 */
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
  const title = page && (page.keeping ? w.keepTitle : w.title(page.number));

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
    if (page) document.title = `${title} – ${page.host}`;
  }, [language, page, title]);

  if (error) {
    const none = error instanceof ConnectError && error.code === Code.NotFound;
    return (
      <Frame language={language} title={none ? w.noLink : w.closed}>
        <p className="text-fg-muted">{none ? w.noLinkText : errorMessage(error)}</p>
      </Frame>
    );
  }
  if (!page) return <Frame language={language} title={w.loading} />;
  const around = { page, language };
  if (checking) return <Frame {...around} title={w.checking} />;
  if (page.state === PayState.SETTLED) {
    return (
      <Frame {...around} title={page.keeping ? w.kept : w.paid}>
        <p role="status" className="text-center sm:text-lg">
          {page.keeping ? w.keptText(page.host) : w.paidText(page.number, page.host)}
        </p>
        <Bills text={w.bills} />
      </Frame>
    );
  }
  if (page.state === PayState.MOVING) {
    return (
      <Frame {...around} title={w.moving}>
        <p role="status" className="text-center sm:text-lg">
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
  const sum = page.owed ? moneyText(page.owed, language) : "";
  return (
    <Frame {...around} title={title ?? ""} sum={page.keeping ? undefined : sum}>
      {page.keeping && <p className="text-center sm:text-lg">{w.keepIntro(page.host)}</p>}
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
          message={message === true ? (page.keeping ? w.notKept : w.notPaid) : message}
          onStart={(options) => {
            setMessage(undefined);
            return client.startPaying({
              token,
              owed: page.owed,
              ...options,
              keepText: options.keep ? page.keepText : "",
            });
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

/** One narrow column. With a sum, that is what one sees first. */
function Frame({
  page,
  language,
  title,
  sum,
  children,
}: {
  page?: ReadPayPageResponse;
  language: Language;
  title: string;
  sum?: string;
  children?: ReactNode;
}) {
  const w = payWords[language];
  return (
    <Front
      foot={page?.foot ?? (page && create(FootSchema, { host: page.host }))}
      language={language}
    >
      <div className="mx-auto flex w-full max-w-125 flex-col gap-5 py-4">
        {sum ? (
          <div className="flex flex-col items-center gap-1 text-center">
            <h1 className="break-words text-fg-muted sm:text-lg">{title}</h1>
            <p>
              <span className="block text-5xl leading-none font-semibold tracking-tighter sm:text-6xl">
                {sum}
              </span>{" "}
              <span className="mt-2 block text-fg-muted">{w.to(page?.host ?? "")}</span>
            </p>
          </div>
        ) : (
          <h1 className="text-center text-3xl leading-tight font-semibold tracking-tight break-words">
            {title}
          </h1>
        )}
        {children}
      </div>
    </Front>
  );
}

const Bills = ({ text }: { text: string }) => (
  <p className="text-center text-sm">
    <a href="/panel/bills" className="underline underline-offset-4">
      {text}
    </a>
  </p>
);

interface StartOptions {
  /** Keep it for the next bills. */
  keep: boolean;
  /** Pay with the way that their bank asked about. */
  confirm: boolean;
}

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
  onStart: (options: StartOptions) => Promise<StartPayingResponse>;
  onDone: () => Promise<void>;
  onRefused: (text?: string) => Promise<void>;
  onFailed: (error: unknown) => void;
}) {
  const w = payWords[language];
  const { keeping } = page;
  const where = useRef<HTMLDivElement>(null);
  const service = useRef<{ stripe: Stripe; elements: Elements }>(undefined);
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading");
  const [busy, setBusy] = useState<"pay" | "confirm">();
  // Nobody sets this tick for them.
  const [keep, setKeep] = useState(false);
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
          ...(keeping
            ? { mode: "setup", setupFutureUsage: "off_session" }
            : { mode: "payment", amount: Number(amount) }),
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
  }, [script, key, amount, currency, language, keeping]);

  function tick(on: boolean) {
    setKeep(on);
    // Then the service shows only what can be used again.
    service.current?.elements.update({ setupFutureUsage: on ? "off_session" : null });
  }

  async function pay(what: "pay" | "confirm") {
    if (!service.current) return;
    const { stripe, elements } = service.current;
    const confirm = what === "confirm";
    setBusy(what);
    try {
      // It says at the fields what is missing.
      if (!confirm && (await elements.submit()).error) return;
      const start = await onStart({ keep: keeping || (keep && !confirm), confirm });
      const options = {
        clientSecret: start.forBrowser,
        redirect: "if_required" as const,
        ...(confirm ? {} : { elements }),
        confirmParams: {
          return_url: location.origin + location.pathname,
          ...(confirm ? { payment_method: start.wayId } : {}),
        },
      };
      const { error } = await (keeping
        ? stripe.confirmSetup(options)
        : stripe.confirmPayment(options));
      if (error) await onRefused(error.message);
      else await onDone();
    } catch (e) {
      onFailed(e);
    } finally {
      setBusy(undefined);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    void pay("pay");
  }

  return (
    <form onSubmit={submit} noValidate className="flex flex-col gap-5">
      <div className="flex flex-col gap-4 rounded-2xl border border-line bg-surface p-5 sm:p-6">
        {page.asks && (
          <div className="flex flex-col gap-3">
            <p>{w.asks(wayName(page.asks, language))}</p>
            <Button
              variant="primary"
              size="lg"
              className="w-full"
              busy={busy === "confirm"}
              disabled={state !== "ready" || busy !== undefined}
              onClick={() => void pay("confirm")}
            >
              {w.confirm(sum)}
            </Button>
            <p>{w.another}</p>
          </div>
        )}
        {state === "loading" && <p className="text-fg-muted">{w.loading}</p>}
        {state === "failed" && <Notice tone="danger">{w.noFields}</Notice>}
        <div ref={where} />
        {state === "ready" && page.keepText && !keeping && (
          <Checkbox
            label={w.keepTick}
            hint={page.keepText}
            checked={keep}
            onChange={(e) => tick(e.target.checked)}
          />
        )}
        {state === "ready" && keeping && <p className="text-sm">{page.keepText}</p>}
      </div>
      {message && <Notice tone="danger">{message}</Notice>}
      {state === "ready" && (
        <Button
          type="submit"
          variant={page.asks ? "secondary" : "primary"}
          busy={busy === "pay"}
          disabled={busy !== undefined}
          size="lg"
          className="min-h-14 w-full"
        >
          {keeping ? w.keepButton : w.button(sum)}
        </Button>
      )}
      <p className="text-center text-sm text-fg-muted">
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
