// SPDX-License-Identifier: AGPL-3.0-only

import { Button, buttonClasses, Card, Spinner } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Circle, CircleCheck } from "lucide-react";
import { useEffect, useRef, useState } from "react";

/** How long the prototype pretends each step takes. */
export const provisioningStepMs = 900;

/**
 * "Your site is being prepared": the steps after payment, live, with a way
 * into the panel when they are done (plan §7.16).
 */
export function Provisioning({
  email,
  domain,
  onRestart,
}: {
  email: string;
  /** The site's domain, if the order has one now. */
  domain: string | null;
  onRestart: () => void;
}) {
  const steps = [
    "Payment received",
    "Creating your hosting account",
    domain ? `Setting up DNS for ${domain}` : "Giving your site a temporary address",
    "Getting an HTTPS certificate",
    "Starting your site",
  ];
  const [current, setCurrent] = useState(1);
  const heading = useRef<HTMLHeadingElement>(null);
  const stepCount = steps.length;
  const ready = current >= stepCount;

  useEffect(() => {
    heading.current?.focus();
  }, []);

  // One timer per step: each finished step starts the next.
  useEffect(() => {
    if (current >= stepCount) return;
    const timer = setTimeout(() => setCurrent(current + 1), provisioningStepMs);
    return () => clearTimeout(timer);
  }, [current, stepCount]);

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <div>
        <h1 ref={heading} tabIndex={-1} className="text-2xl font-semibold outline-none">
          {ready ? "Your site is ready" : "Your site is being prepared"}
        </h1>
        <p className="mt-1 text-fg-muted">
          We sent the receipt to {email}. You can leave this page: we email you when it is ready.
        </p>
      </div>
      <Card title="Progress">
        <p role="status" className="sr-only">
          {ready
            ? "All steps are done."
            : `Step ${current + 1} of ${steps.length}: ${steps[current]}.`}
        </p>
        <ol className="flex flex-col gap-3">
          {steps.map((step, i) => {
            const state = i < current ? "done" : i === current ? "running" : "waiting";
            return (
              <li key={step} className="flex items-center gap-3">
                {state === "done" && (
                  <CircleCheck aria-hidden size={18} className="shrink-0 text-success-fg" />
                )}
                {state === "running" && <Spinner size={18} />}
                {state === "waiting" && (
                  <Circle aria-hidden size={18} className="shrink-0 text-fg-muted" />
                )}
                <span className={state === "waiting" ? "text-fg-muted" : undefined}>
                  {step}
                  <span className="sr-only">
                    {state === "done" ? " (done)" : state === "running" ? " (in progress)" : ""}
                  </span>
                </span>
              </li>
            );
          })}
        </ol>
      </Card>
      <div className="flex flex-wrap gap-3">
        {ready && (
          <Link to="/panel" className={buttonClasses({ variant: "primary", size: "md" })}>
            Go to your panel
          </Link>
        )}
        <Button size="md" variant="ghost" onClick={onRestart}>
          Place another sample order
        </Button>
      </div>
    </div>
  );
}
