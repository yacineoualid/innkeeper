// SPDX-License-Identifier: AGPL-3.0-only

// The little of Stripe's program for browsers that the page for paying uses. Stripe allows
// nobody to serve a copy of it, so it comes from Stripe each time.

export interface StripeError {
  message?: string;
  code?: string;
  type?: string;
}

export interface Fields {
  mount(where: HTMLElement): void;
  unmount(): void;
  on(event: "ready" | "loaderror", then: (event: { error?: StripeError }) => void): void;
}

export interface Elements {
  create(kind: "payment", options?: Record<string, unknown>): Fields;
  update(options: Record<string, unknown>): unknown;
  submit(): Promise<{ error?: StripeError }>;
}

interface Confirm {
  /** Not there if they confirm a way that was kept, which is in the parameters then. */
  elements?: Elements;
  clientSecret: string;
  confirmParams: { return_url: string; payment_method?: string };
  redirect: "if_required";
}

export interface Stripe {
  elements(options: Record<string, unknown>): Elements;
  confirmPayment(options: Confirm): Promise<{ error?: StripeError }>;
  confirmSetup(options: Confirm): Promise<{ error?: StripeError }>;
}

type NewStripe = (key: string, options?: { locale?: string }) => Stripe;

declare global {
  interface Window {
    Stripe?: NewStripe;
  }
}

let loading: Promise<void> | undefined;

/** Loads the program from its address, once. */
export async function loadStripe(from: string): Promise<NewStripe> {
  loading ??= new Promise((resolve, reject) => {
    const script = document.createElement("script");
    script.src = from;
    script.onload = () => resolve();
    script.onerror = () => reject(new Error("it did not load"));
    document.head.append(script);
  });
  try {
    await loading;
  } catch (e) {
    loading = undefined; // the next one tries again
    throw e;
  }
  if (!window.Stripe) throw new Error("there is no Stripe in it");
  return window.Stripe;
}

/** The look of the page, for the fields that Stripe draws in a frame of its own. */
export function appearance(of: Element = document.documentElement) {
  const style = getComputedStyle(of);
  const token = (name: string) => style.getPropertyValue(`--ik-${name}`).trim();
  const variables: Record<string, string> = {
    colorPrimary: token("primary"),
    colorBackground: token("surface"),
    colorText: token("fg"),
    colorTextSecondary: token("fg-muted"),
    colorDanger: token("danger"),
    borderRadius: "6px",
    fontFamily: "system-ui, sans-serif",
  };
  // Stripe refuses a variable that is empty.
  return {
    theme: "stripe",
    variables: Object.fromEntries(Object.entries(variables).filter(([, v]) => v !== "")),
  };
}
