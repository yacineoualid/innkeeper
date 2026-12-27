// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  type Gateway,
  type GatewayRight,
  GatewayService,
  type OddPayment,
  type ReadGatewayResponse,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { FraudWarnings } from "./FraudWarnings.tsx";
import { GatewayMoney } from "./GatewayMoney.tsx";
import { LostPayments } from "./LostPayments.tsx";

/** Where Stripe has the keys of an account. */
const KEYS = {
  real: "https://dashboard.stripe.com/apikeys",
  trial: "https://dashboard.stripe.com/test/apikeys",
};

/** The account with a payment service, through which customers pay by card (ADR-0049). */
export function GatewayPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending } = useQuery(GatewayService.method.readGateway, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  return (
    <>
      <FraudWarnings canManage={canManage} />
      {data.odd.length > 0 && <Odd payments={data.odd} />}
      {data.lost.length > 0 && <LostPayments payments={data.lost} canManage={canManage} />}
      {data.gateway ? (
        <Connected gateway={data.gateway} rights={data.rights} canManage={canManage} />
      ) : (
        <None gateway={data} canManage={canManage} />
      )}
      <GatewayMoney canManage={canManage} connected={data.gateway?.real ?? false} />
    </>
  );
}

/** Payments that are not what was asked for. Nothing of them is in the books. */
function Odd({ payments }: { payments: OddPayment[] }) {
  return (
    <Card
      title="Payments that Innkeeper did not book"
      description="They are not what it asked for, so somebody has to look at them at Stripe. Then write the money down for the customer, or give it back there."
    >
      <ul
        aria-label="Payments that were not booked"
        className="flex flex-col divide-y divide-line text-sm"
      >
        {payments.map((p) => (
          <li key={p.paymentId} className="flex flex-col gap-1 py-2">
            <span>
              {p.at && `${formatTime(p.at)}, `}
              {p.customerId ? (
                <Link
                  to="/console/bills/$customerId/$invoiceId"
                  params={{ customerId: p.customerId, invoiceId: p.invoiceId }}
                  className="font-medium underline underline-offset-4"
                >
                  {p.customerName}, {p.invoiceNumber}
                </Link>
              ) : (
                p.invoiceNumber
              )}
              {p.amount && `, ${moneyText(p.amount)}`}
            </span>
            <span>{sentence(p.problem)}</span>
            <span className="font-mono text-xs break-all text-fg-muted">{p.paymentId}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function None({ gateway, canManage }: { gateway: ReadGatewayResponse; canManage: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <Card
      title="Cards and other ways to pay"
      description="Your customers pay by bank transfer now. With an account at Stripe, they can also pay by card, Apple Pay, Google Pay, SEPA debit, PayPal and what else is usual where they live, and have the next bills paid by themselves."
    >
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          The money goes to your own account there, and from there to your bank. Stripe takes a fee
          for each payment. Innkeeper takes nothing.
        </p>
        {!canManage && <p>No payment service is connected.</p>}
        {canManage && !open && (
          <div>
            <Button variant="primary" onClick={() => setOpen(true)}>
              Connect Stripe…
            </Button>
          </div>
        )}
        {open && <ConnectForm rights={gateway.rights} onCancel={() => setOpen(false)} />}
      </div>
    </Card>
  );
}

/** What a key has to be allowed, as Stripe's page has it. */
function Rights({ rights, missing = [] }: { rights: GatewayRight[]; missing?: string[] }) {
  return (
    <ul className="mt-2 flex flex-col divide-y divide-line rounded-md border border-line">
      {rights.map((r) => (
        <li
          key={r.name}
          className="flex flex-wrap items-baseline justify-between gap-x-4 px-3 py-2"
        >
          <span className="min-w-0">
            <span className="font-medium">{r.name}</span>{" "}
            <span className="text-fg-muted">{r.why}</span>
          </span>
          <span className="flex items-center gap-2">
            {r.optional && <span className="text-fg-muted">If you need it</span>}
            {missing.includes(r.name) && (
              <Badge tone={r.optional ? "neutral" : "warning"}>Missing</Badge>
            )}
            <span>{r.write ? "Write" : "Read"}</span>
          </span>
        </li>
      ))}
    </ul>
  );
}

function ConnectForm({
  rights,
  again = false,
  onCancel,
}: {
  rights: GatewayRight[];
  /** Another key of the account that is connected. */
  again?: boolean;
  onCancel: () => void;
}) {
  const client = createClient(GatewayService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [publicKey, setPublicKey] = useState("");
  const [secretKey, setSecretKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!publicKey.trim() || !secretKey.trim()) return setError("Enter both keys.");
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => client.connectGateway({ service: "stripe", publicKey, secretKey }));
      await queries.invalidateQueries();
      onCancel();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const link = (href: string, text: string) => (
    <a href={href} target="_blank" rel="noreferrer" className="underline underline-offset-4">
      {text}
    </a>
  );
  return (
    <form onSubmit={submit} noValidate aria-label="Connect Stripe" className="flex flex-col gap-4">
      <ol className="flex list-decimal flex-col gap-3 pl-5">
        <li>
          Open {link(KEYS.real, "the keys of your account")} at Stripe. To try it out without real
          money, take {link(KEYS.trial, "the keys for tests")}.
        </li>
        <li>
          Choose “Create secret key” and then the one with rights that you choose, which is a
          restricted key. Search there for each of these rights, and give it no others:
          <Rights rights={rights} />
        </li>
        <li>Copy that key and the publishable one into the fields here.</li>
      </ol>
      <Field
        label="Publishable key"
        hint="It begins with pk_. Browsers get it, and it is no secret."
        autoComplete="off"
        spellCheck={false}
        value={publicKey}
        onChange={(e) => setPublicKey(e.target.value)}
      />
      <Field
        label="Restricted key"
        hint="It begins with rk_. Nobody can read it here again. Never enter one that begins with sk_: it may do everything with your account."
        type="password"
        autoComplete="off"
        value={secretKey}
        onChange={(e) => setSecretKey(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {again ? "Replace the key" : "Connect"}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function Connected({
  gateway: g,
  rights,
  canManage,
}: {
  gateway: Gateway;
  rights: GatewayRight[];
  canManage: boolean;
}) {
  const client = createClient(GatewayService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [open, setOpen] = useState<"key" | "end">();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  async function run(what: string, action: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await stepUp(action);
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  const lacks = rights.filter((r) => !r.optional && g.missing.includes(r.name));
  const works = !g.problem && lacks.length === 0 && !g.catchingUp;
  return (
    <>
      {!g.real && (
        <Notice tone="warning" title="This is for trying out">
          The key is one for tests: no real money moves, and nothing that is paid gets into your
          books. Only the customer below sees the ways to pay.
        </Notice>
      )}
      <Card
        title="Stripe"
        description={
          works && g.real
            ? "Your customers can pay their bills by card, and in the other ways that you turned on at Stripe."
            : undefined
        }
      >
        <div className="flex flex-col gap-4 text-sm">
          {g.problem && (
            <Notice
              tone="danger"
              title={g.problemSince && `Since ${formatTime(g.problemSince)}, nobody can pay`}
            >
              {g.problem}
            </Notice>
          )}
          {!g.problem && g.catchingUp && (
            <Notice tone="info" title="Innkeeper was put back from a backup">
              It asks Stripe which bills were paid since. Until it knows, nobody can pay through
              Stripe, so that nobody pays twice. That takes some minutes.
            </Notice>
          )}
          {!g.problem && lacks.length > 0 && (
            <Notice tone="warning" title="The key lacks rights, so nobody can pay yet">
              Add at Stripe:{" "}
              {lacks.map((r) => `${r.name} (${r.write ? "Write" : "Read"})`).join(", ")}. Then check
              it again.
            </Notice>
          )}
          <dl className="grid gap-x-6 gap-y-2 sm:grid-cols-[max-content_1fr]">
            <dt className="text-fg-muted">Account</dt>
            <dd className="break-words">
              {g.accountName ? `${g.accountName} (${g.accountId})` : g.accountId}
            </dd>
            <dt className="text-fg-muted">Key</dt>
            <dd>
              A restricted one that ends in <span className="font-mono">{g.keyHint}</span>
              {g.connectedAt && `, connected on ${formatDate(g.connectedAt)}`}
            </dd>
            {g.checkedAt && (
              <>
                <dt className="text-fg-muted">Checked</dt>
                <dd>{formatTime(g.checkedAt)}</dd>
              </>
            )}
          </dl>
          {g.missing.length > 0 && <Rights rights={rights} missing={g.missing} />}
          {g.notShown.length > 0 && (
            <Notice tone="warning" title="Not shown on your page for paying">
              <ul className="flex flex-col gap-1">
                {g.notShown.map((w) => (
                  <li key={w}>{sentence(w)}</li>
                ))}
              </ul>
            </Notice>
          )}
          {g.real && (
            <p className="text-fg-muted">
              Which ways to pay there are, you choose{" "}
              <a
                href="https://dashboard.stripe.com/settings/payment_methods"
                target="_blank"
                rel="noreferrer"
                className="underline underline-offset-4"
              >
                at Stripe
              </a>
              . It shows each customer those that suit them.
            </p>
          )}
          {error && <Notice tone="danger">{error}</Notice>}
          {canManage && !open && (
            <div className="flex flex-wrap gap-2">
              <Button
                busy={busy === "check"}
                onClick={() => void run("check", () => client.checkGateway({}))}
              >
                Check the key
              </Button>
              <Button onClick={() => setOpen("key")}>Replace the key…</Button>
              <Button onClick={() => setOpen("end")}>Disconnect…</Button>
            </div>
          )}
          {open === "key" && (
            <ConnectForm rights={rights} again onCancel={() => setOpen(undefined)} />
          )}
          {open === "end" && (
            <div className="flex flex-col gap-3 rounded-md border border-line p-3">
              <p>
                Innkeeper forgets the key, and customers can pay by bank transfer alone. What was
                paid stays in the books. Remove the key at Stripe, too.
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="danger"
                  busy={busy === "end"}
                  onClick={() => void run("end", () => client.disconnectGateway({}))}
                >
                  Disconnect Stripe
                </Button>
                <Button onClick={() => setOpen(undefined)}>Cancel</Button>
              </div>
            </div>
          )}
        </div>
      </Card>
      {!g.real && <Trial gateway={g} canManage={canManage} />}
    </>
  );
}

/** Who sees the ways to pay while no real money moves. */
function Trial({ gateway: g, canManage }: { gateway: Gateway; canManage: boolean }) {
  const client = createClient(GatewayService, useTransport());
  const queries = useQueryClient();
  const customers = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function choose(customerId: string) {
    setBusy(true);
    setError(undefined);
    try {
      await client.setTrialCustomer({ customerId });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card
      title="Who tries it"
      description="Make a customer with your own address for it, write a bill for them, and pay it with one of Stripe's test cards, such as 4242 4242 4242 4242. The bill stays open."
    >
      <div className="flex flex-col gap-3 text-sm">
        {canManage ? (
          <SelectField
            label="Customer"
            className="sm:max-w-80"
            value={g.trialCustomerId}
            disabled={busy}
            onChange={(e) => void choose(e.target.value)}
          >
            <option value="">Nobody</option>
            {g.trialCustomerId && !customers.some((c) => c.id === g.trialCustomerId) && (
              <option value={g.trialCustomerId}>{g.trialCustomerName}</option>
            )}
            {customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
        ) : (
          <p>{g.trialCustomerName || "Nobody"}</p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
