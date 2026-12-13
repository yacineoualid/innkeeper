// SPDX-License-Identifier: AGPL-3.0-only

import {
  Badge,
  Button,
  Card,
  Checkbox,
  ChoiceGroup,
  Field,
  Notice,
  SegmentedControl,
  SelectField,
  Switch,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { CircleCheck, KeyRound } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import {
  type AddOnId,
  addOns,
  countries,
  type DomainResult,
  findCountry,
  findPlan,
  looksLikeVatNumber,
  monthsCharged,
  type Order,
  type Period,
  type PlanId,
  parseDomainQuery,
  planPrice,
  plans,
  sellerCountry,
  summarise,
} from "../../lib/checkout.ts";
import { formatMoney } from "../../lib/format.ts";
import { PrototypeNotice } from "../PrototypeNotice.tsx";
import { type DomainChoice, DomainStep } from "./DomainStep.tsx";
import { OrderSummary } from "./OrderSummary.tsx";
import { Provisioning } from "./Provisioning.tsx";

/** How long the prototype pretends a passkey or a payment takes. */
export const actionDelayMs = 700;

type PaymentMethod = "card" | "sepa" | "paypal";

/** The one-page checkout, on sample prices (plan §7.16). */
export function Checkout() {
  const [run, setRun] = useState(0);
  const [placed, setPlaced] = useState<{ email: string; domain: string | null } | null>(null);
  if (placed) {
    return (
      <Provisioning
        email={placed.email}
        domain={placed.domain}
        onRestart={() => {
          setPlaced(null);
          setRun((r) => r + 1);
        }}
      />
    );
  }
  // A new key starts a fresh, empty form after "Place another sample order".
  return <CheckoutForm key={run} onPlaced={setPlaced} />;
}

function CheckoutForm({
  onPlaced,
}: {
  onPlaced: (order: { email: string; domain: string | null }) => void;
}) {
  const [plan, setPlan] = useState<PlanId>("pro");
  const [period, setPeriod] = useState<Period>("year");
  const [domainChoice, setDomainChoice] = useState<DomainChoice>("new");
  const [domain, setDomain] = useState<DomainResult | null>(null);
  const [ownDomain, setOwnDomain] = useState("");
  const [extras, setExtras] = useState<AddOnId[]>([]);
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [passkey, setPasskey] = useState<"none" | "creating" | "created">("none");
  const [country, setCountry] = useState("FR");
  const [business, setBusiness] = useState(false);
  const [company, setCompany] = useState("");
  const [vatNumber, setVatNumber] = useState("");
  const [coupon, setCoupon] = useState("");
  const [method, setMethod] = useState<PaymentMethod>("card");
  const [terms, setTerms] = useState(false);
  // After a first try, errors follow the form, so each clears once fixed.
  const [submitted, setSubmitted] = useState(false);
  const [paying, setPaying] = useState(false);
  const errorSummary = useRef<HTMLDivElement>(null);

  const chosenPlan = findPlan(plan);
  const chosenCountry = findCountry(country);
  const vatValid = looksLikeVatNumber(country, vatNumber);
  const order: Order = {
    plan,
    period,
    domain,
    addOns: extras,
    country,
    business,
    vatNumber: business && vatValid ? vatNumber : "",
    coupon,
  };
  const summary = summarise(order);
  const each = period === "year" ? "a year" : "a month";
  const errors = submitted ? validate() : {};

  function validate(): Record<string, string> {
    const found: Record<string, string> = {};
    if (domainChoice === "new" && !domain) {
      found["domain-query"] = "Search for a domain and choose one, or decide later.";
    }
    if (domainChoice === "own" && !parseDomainQuery(ownDomain)?.tld) {
      found["own-domain"] = "Enter your domain with its ending, such as example.com.";
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim())) {
      found.email = "Enter your email address, such as name@example.com.";
    }
    if (name.trim() === "") found.name = "Enter your name.";
    if (passkey !== "created") found.passkey = "Create a passkey: it is how you sign in.";
    if (business && vatNumber.trim() !== "" && !vatValid) {
      found.vat = `Enter a VAT number that starts with ${chosenCountry.vatPrefix ?? country}, or leave it empty.`;
    }
    if (!terms) found.terms = "Accept the terms to continue.";
    return found;
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    const found = validate();
    setSubmitted(true);
    if (Object.keys(found).length > 0) {
      // Let the summary render, then take the reader to it.
      setTimeout(() => errorSummary.current?.focus(), 0);
      return;
    }
    setPaying(true);
    setTimeout(() => {
      window.scrollTo(0, 0);
      onPlaced({
        email: email.trim(),
        domain:
          domainChoice === "new"
            ? (domain?.name ?? null)
            : domainChoice === "own"
              ? ownDomain.trim().toLowerCase()
              : null,
      });
    }, actionDelayMs);
  }

  function createPasskey() {
    setPasskey("creating");
    setTimeout(() => setPasskey("created"), actionDelayMs);
  }

  return (
    <div className="flex flex-col gap-6">
      <PrototypeNotice>
        This is how the one-page checkout will work. Prices, tax rates and domain availability are
        made up; no account is created and no money moves. The real checkout arrives in milestone
        P3.
      </PrototypeNotice>
      <div>
        <h1 className="text-2xl font-semibold">Order hosting</h1>
        <p className="mt-1 text-fg-muted">
          Everything on one page. Your site is online with HTTPS a minute after you pay.
        </p>
      </div>

      <form
        noValidate
        onSubmit={submit}
        className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(18rem,22rem)] lg:items-start"
      >
        <div className="flex min-w-0 flex-col gap-6">
          {Object.keys(errors).length > 0 && (
            <div ref={errorSummary} tabIndex={-1} className="outline-none">
              <Notice tone="danger" title="Check these before you pay">
                <ul className="mt-1 list-disc ps-5">
                  {Object.entries(errors).map(([id, message]) => (
                    <li key={id}>
                      <a
                        href={`#${id}`}
                        className="underline underline-offset-4"
                        onClick={(e) => {
                          e.preventDefault();
                          document.getElementById(id)?.focus();
                        }}
                      >
                        {message}
                      </a>
                    </li>
                  ))}
                </ul>
              </Notice>
            </div>
          )}

          <Card title="Plan">
            <div className="flex flex-col gap-4">
              <SegmentedControl
                legend="Billing"
                name="period"
                value={period}
                onChange={setPeriod}
                options={[
                  { value: "month", label: "Monthly" },
                  {
                    value: "year",
                    label: "Yearly",
                    aside: <Badge tone="accent">2 months free</Badge>,
                  },
                ]}
              />
              <ChoiceGroup
                legend="Plan"
                name="plan"
                value={plan}
                onChange={(next) => {
                  setPlan(next);
                }}
                choices={plans.map((p) => ({
                  value: p.id,
                  label: p.name,
                  hint: p.features,
                  aside: (
                    <span className="flex flex-col items-end gap-1 text-end">
                      <span className="font-semibold tabular-nums">
                        {formatMoney(planPrice(p, period))}
                      </span>
                      <span className="text-xs text-fg-muted">{each}</span>
                      {p.popular && <Badge tone="accent">Popular</Badge>}
                    </span>
                  ),
                }))}
              />
            </div>
          </Card>

          <Card title="Domain">
            <DomainStep
              choice={domainChoice}
              onChoice={setDomainChoice}
              domain={domain}
              onDomain={setDomain}
              ownDomain={ownDomain}
              onOwnDomain={setOwnDomain}
              errors={errors}
            />
          </Card>

          <Card title="Add-ons" description="Change or remove them later from your panel.">
            <div className="flex flex-col gap-3">
              {addOns.map((a) => {
                const included = chosenPlan.includes?.includes(a.id) ?? false;
                return (
                  <Checkbox
                    key={a.id}
                    label={a.name}
                    hint={included ? `${a.hint}. Included in ${chosenPlan.name}.` : a.hint}
                    disabled={included}
                    checked={included || extras.includes(a.id)}
                    onChange={(e) =>
                      setExtras((x) =>
                        e.target.checked ? [...x, a.id] : x.filter((id) => id !== a.id),
                      )
                    }
                    aside={
                      <span className="tabular-nums">
                        {included
                          ? "Included"
                          : `${formatMoney(a.monthlyCents * monthsCharged(period))} ${each}`}
                      </span>
                    }
                  />
                );
              })}
            </div>
          </Card>

          <Card
            title="Your account"
            description={
              <>
                Already a customer?{" "}
                <Link to="/sign-in" className="font-medium text-primary-fg underline">
                  Sign in
                </Link>
              </>
            }
          >
            <div className="flex flex-col gap-4">
              <Field
                id="email"
                label="Email"
                type="email"
                autoComplete="email"
                hint="For receipts and to sign in on a new device."
                error={errors.email}
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
              <Field
                id="name"
                label="Full name"
                autoComplete="name"
                error={errors.name}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
              <div className="flex flex-col gap-2">
                <p id="passkey-help" className="text-sm">
                  <span className="font-medium">No password to invent.</span>{" "}
                  <span className="text-fg-muted">
                    A passkey lets you sign in with your fingerprint, face or screen lock.
                  </span>
                </p>
                {passkey === "created" ? (
                  <p role="status" className="flex items-center gap-2 text-sm text-success-fg">
                    <CircleCheck aria-hidden size={16} />
                    Passkey created on this device.
                  </p>
                ) : (
                  <Button
                    id="passkey"
                    size="md"
                    className="w-fit"
                    busy={passkey === "creating"}
                    onClick={createPasskey}
                    aria-describedby={
                      errors.passkey ? "passkey-help passkey-error" : "passkey-help"
                    }
                  >
                    <KeyRound aria-hidden size={16} />
                    Create a passkey
                  </Button>
                )}
                {errors.passkey && (
                  <p id="passkey-error" className="text-xs font-medium text-danger-fg">
                    {errors.passkey}
                  </p>
                )}
              </div>
            </div>
          </Card>

          <Card title="Billing details">
            <div className="flex flex-col gap-4">
              <SelectField
                id="country"
                label="Country"
                autoComplete="country"
                hint="It sets the VAT rate."
                value={country}
                onChange={(e) => setCountry(e.target.value)}
              >
                {countries.map((c) => (
                  <option key={c.code} value={c.code}>
                    {c.name}
                  </option>
                ))}
              </SelectField>
              <Switch
                label="I am buying for a business"
                hint="Add your company and VAT number to the invoice."
                checked={business}
                onChange={setBusiness}
              />
              {business && (
                <>
                  <Field
                    id="company"
                    label="Company name"
                    autoComplete="organization"
                    value={company}
                    onChange={(e) => setCompany(e.target.value)}
                  />
                  {chosenCountry.vatBp > 0 && (
                    <Field
                      id="vat"
                      label="VAT number (optional)"
                      autoComplete="off"
                      spellCheck={false}
                      hint={
                        country === sellerCountry
                          ? "Shown on your invoice."
                          : "With a valid number, you pay no VAT here: you account for it yourself (reverse charge)."
                      }
                      error={errors.vat}
                      value={vatNumber}
                      onChange={(e) => setVatNumber(e.target.value)}
                    />
                  )}
                </>
              )}
            </div>
          </Card>

          <Card title="Payment">
            <div className="flex flex-col gap-4">
              <p className="text-sm text-fg-muted">
                On devices that support them, Apple Pay and Google Pay buttons appear here.
              </p>
              <ChoiceGroup
                legend="Pay with"
                name="method"
                layout="grid"
                value={method}
                onChange={setMethod}
                choices={[
                  { value: "card", label: "Card", hint: "Visa, Mastercard, Amex" },
                  { value: "sepa", label: "SEPA Direct Debit", hint: "From a euro account" },
                  { value: "paypal", label: "PayPal", hint: "You confirm on PayPal" },
                ]}
              />
              <div className="rounded-md border border-dashed border-line-strong px-4 py-6 text-center text-sm text-fg-muted">
                {method === "paypal"
                  ? "After Pay, PayPal opens to confirm the payment."
                  : "The payment provider's secure form appears here. Card and bank details never reach this server."}
              </div>
            </div>
          </Card>
        </div>

        <OrderSummary
          summary={summary}
          period={period}
          domain={domainChoice === "new" ? domain : null}
          coupon={coupon}
          onCoupon={setCoupon}
          terms={terms}
          onTerms={setTerms}
          errors={errors}
          busy={paying}
        />
      </form>
    </div>
  );
}
