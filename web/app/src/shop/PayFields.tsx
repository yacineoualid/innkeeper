// SPDX-License-Identifier: AGPL-3.0-only

import type { Checkout } from "@innkeeper/api";
import { type RefObject, useEffect, useRef, useState } from "react";
import { appearance, type Elements, loadStripe, type Stripe } from "../pay/stripe.ts";

/** The payment service's program, once its fields are there. */
export interface Fields {
  stripe: Stripe;
  elements: Elements;
}

export type FieldsState = "loading" | "ready" | "failed";

/**
 * The fields of the payment service, which draws them itself. Another sum changes them, and
 * does not empty them: somebody may have entered a card already.
 */
export function PayFields({
  checkout: { script, key, amount, currency },
  keep,
  language,
  fields,
  onState,
}: {
  checkout: Checkout;
  /** The way to pay is kept for the next bills: then only what can be used again is shown. */
  keep: boolean;
  language: string;
  fields: RefObject<Fields | undefined>;
  onState: (state: FieldsState) => void;
}) {
  const where = useRef<HTMLDivElement>(null);
  const sum = useRef({ amount, currency });
  sum.current = { amount, currency };
  const say = useRef(onState);
  say.current = onState;
  // Counts how often they were made, so that the sum is told to new ones, too.
  const [made, setMade] = useState(0);

  useEffect(() => {
    const at = where.current;
    if (!at) return;
    let over = false;
    let end = () => {};
    say.current("loading");
    loadStripe(script).then(
      (create) => {
        if (over) return;
        const stripe = create(key, { locale: language });
        const elements = stripe.elements({
          mode: "payment",
          amount: Number(sum.current.amount),
          currency: sum.current.currency,
          ...(keep ? { setupFutureUsage: "off_session" } : {}),
          locale: language,
          appearance: appearance(),
        });
        const drawn = elements.create("payment");
        drawn.on("ready", () => say.current("ready"));
        drawn.on("loaderror", () => say.current("failed"));
        drawn.mount(at);
        fields.current = { stripe, elements };
        setMade((n) => n + 1);
        end = () => {
          fields.current = undefined;
          drawn.unmount();
        };
      },
      () => !over && say.current("failed"),
    );
    return () => {
      over = true;
      end();
    };
  }, [script, key, keep, language, fields]);

  useEffect(() => {
    if (made > 0) fields.current?.elements.update({ amount: Number(amount), currency });
  }, [made, amount, currency, fields]);

  return <div ref={where} />;
}
