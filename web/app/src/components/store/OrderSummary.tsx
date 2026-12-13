// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Card, Checkbox, Field, PrimaryButton } from "@innkeeper/ui";
import { CircleCheck, Lock } from "lucide-react";
import { useState } from "react";
import { type DomainResult, findCoupon, type Period, type Summary } from "../../lib/checkout.ts";
import { formatMoney } from "../../lib/format.ts";

/**
 * The live summary beside the form: every line, VAT, the total due today and
 * what renews. The total is announced to screen readers when it changes.
 */
export function OrderSummary({
  summary,
  period,
  domain,
  coupon,
  onCoupon,
  terms,
  onTerms,
  errors,
  busy,
}: {
  summary: Summary;
  period: Period;
  domain: DomainResult | null;
  coupon: string;
  onCoupon: (code: string) => void;
  terms: boolean;
  onTerms: (accepted: boolean) => void;
  errors: Record<string, string>;
  busy: boolean;
}) {
  const total = formatMoney(summary.totalCents);
  const each = period === "year" ? "a year" : "a month";
  return (
    <Card title="Summary" className="lg:sticky lg:top-6">
      <div className="flex flex-col gap-4">
        <dl className="flex flex-col gap-2">
          {summary.lines.map((l) => (
            <div key={l.label} className="flex items-baseline justify-between gap-3">
              <dt className="min-w-0">
                <span className="break-words">{l.label}</span>
                {l.detail && <span className="block text-xs text-fg-muted">{l.detail}</span>}
              </dt>
              <dd className="tabular-nums">{formatMoney(l.cents)}</dd>
            </div>
          ))}
          <div className="flex items-baseline justify-between gap-3 border-t border-line pt-2">
            <dt>Subtotal</dt>
            <dd className="tabular-nums">{formatMoney(summary.subtotalCents)}</dd>
          </div>
          <div className="flex items-baseline justify-between gap-3">
            <dt>
              {summary.vat.label}
              {summary.vat.kind === "reverse" && (
                <span className="block text-xs text-fg-muted">
                  You account for VAT in your own country.
                </span>
              )}
            </dt>
            <dd className="tabular-nums">{formatMoney(summary.vat.cents)}</dd>
          </div>
          <div className="flex items-baseline justify-between gap-3 border-t border-line pt-2 text-base font-semibold">
            <dt>Due today</dt>
            <dd className="tabular-nums">{total}</dd>
          </div>
        </dl>
        <p aria-live="polite" className="sr-only">
          Due today: {total}
        </p>
        <p className="text-xs text-fg-muted">
          Then {formatMoney(summary.renewalCents)} {each}, with VAT, until you cancel.
          {domain && ` ${domain.name} renews at ${formatMoney(domain.yearlyCents)} a year.`}
        </p>

        <CouponField coupon={coupon} onCoupon={onCoupon} />

        <Checkbox
          id="terms"
          label="I accept the terms of service and the privacy policy."
          error={errors.terms}
          checked={terms}
          onChange={(e) => onTerms(e.target.checked)}
        />
        <PrimaryButton busy={busy}>
          <Lock aria-hidden size={16} />
          Pay {total}
        </PrimaryButton>
        <p className="text-center text-xs text-fg-muted">Cancel at any time from your panel.</p>
      </div>
    </Card>
  );
}

function CouponField({ coupon, onCoupon }: { coupon: string; onCoupon: (c: string) => void }) {
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | undefined>();
  const applied = coupon ? findCoupon(coupon) : null;

  if (applied) {
    return (
      <div className="flex items-center justify-between gap-3 text-sm">
        <p role="status" className="flex items-center gap-1.5 text-success-fg">
          <CircleCheck aria-hidden size={16} />
          {applied.code} applied
        </p>
        <Button variant="ghost" onClick={() => onCoupon("")}>
          Remove
        </Button>
      </div>
    );
  }

  function apply() {
    if (findCoupon(code)) {
      setError(undefined);
      setCode("");
      onCoupon(code);
    } else {
      setError("This code is not valid. Check it, or ask whoever gave it to you.");
    }
  }

  return (
    <div className="flex flex-col gap-2 sm:flex-row sm:items-start lg:flex-col lg:items-stretch xl:flex-row xl:items-start">
      <Field
        id="coupon"
        className="min-w-0 flex-1"
        label="Coupon code"
        hint="Sample code: WELCOME10."
        autoComplete="off"
        spellCheck={false}
        error={error}
        value={code}
        onChange={(e) => setCode(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            apply();
          }
        }}
      />
      <div className="sm:mt-[1.625rem] lg:mt-0 xl:mt-[1.625rem]">
        <Button size="md" onClick={apply}>
          Apply
        </Button>
      </div>
    </div>
  );
}
