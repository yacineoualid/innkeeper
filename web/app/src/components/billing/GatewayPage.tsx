// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  type Gateway,
  type GatewayRight,
  GatewayService,
  SellerService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  Field,
  Notice,
  PageHead,
  Rule,
  Rules,
  SelectField,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Where Stripe has the keys of an account. */
const KEYS = {
  real: "https://dashboard.stripe.com/apikeys",
  trial: "https://dashboard.stripe.com/test/apikeys",
};

/** How customers pay: to the bank, and through a payment service with the host's own account there (ADR-0049). */
export function GatewayPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending } = useQuery(GatewayService.method.readGateway, {});
  const seller = useQuery(SellerService.method.readSeller, {}).data?.seller;
  const [connecting, setConnecting] = useState(false);
  const close = () => setConnecting(false);
  const g = data?.gateway;
  const bank = !!seller?.bank?.number;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Ways to pay"
        actions={
          canManage &&
          data &&
          !g && (
            <Button variant="primary" onClick={() => setConnecting(true)}>
              Connect Stripe…
            </Button>
          )
        }
      >
        {data && seller && howTheyPay(bank, g)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && seller && (
        <Rules label="Ways to pay">
          <Rule
            name="Bank transfer"
            holds={bank ? `To ${seller.bank?.number}` : "No bank account is entered"}
            action={
              <Link
                to="/console/sales/{-$section}"
                params={{ section: "seller" }}
                className={textLink}
              >
                {bank ? "Change it" : "Enter yours"}
              </Link>
            }
          >
            {bank
              ? "It stands on each bill, with a code that banking apps read. What comes, you enter under Payments."
              : "With yours on each bill, customers can pay without a card, and without a fee for you."}
          </Rule>
          {!g && (
            <Rule name="Cards and other ways" holds="Not yet">
              With an account at Stripe, they can also pay by card, Apple Pay, Google Pay, SEPA
              debit, PayPal and what else is usual where they live, and have the next bills paid by
              themselves. The money goes to your own account there, and from there to your bank.
              Stripe takes a fee for each payment. Innkeeper takes nothing.
            </Rule>
          )}
        </Rules>
      )}
      {data && g && <Connected gateway={g} rights={data.rights} canManage={canManage} />}
      {data && (g || data.odd.length + data.lost.length > 0) && (
        <p className="text-sm text-fg-muted">
          What came through Stripe, what a bank took back, and what needs a look is under{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "payments" }}
            className={textLink}
          >
            Payments
          </Link>
          .
        </p>
      )}
      {data && connecting && <ConnectForm rights={data.rights} onCancel={close} />}
    </div>
  );
}

function howTheyPay(bank: boolean, g: Gateway | undefined): string {
  if (g?.real && !g.problem) {
    return bank
      ? "Your customers pay by bank transfer, by card and in other ways."
      : "Your customers pay by card and in other ways, and not by bank transfer.";
  }
  return bank
    ? "Your customers pay by bank transfer now."
    : "Your customers cannot pay you yet: enter your bank account, or connect Stripe.";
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
  const id = useId();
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
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onCancel()}
      title={again ? "Another key for Stripe" : "Connect Stripe"}
      keep
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            {again ? "Replace the key" : "Connect"}
          </Button>
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={submit}
        noValidate
        aria-label="Connect Stripe"
        className="flex flex-col gap-4 text-sm"
      >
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
      </form>
    </Dialog>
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
          {canManage && (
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
            <Dialog
              open
              onOpenChange={(to) => !to && !busy && setOpen(undefined)}
              title="Disconnect Stripe?"
              description="Innkeeper forgets the key, and customers can pay by bank transfer alone. What was paid stays in the books. Remove the key at Stripe, too."
              footer={
                <>
                  <Button
                    variant="danger"
                    busy={busy === "end"}
                    onClick={() => void run("end", () => client.disconnectGateway({}))}
                  >
                    Disconnect Stripe
                  </Button>
                  <Button disabled={busy !== ""} onClick={() => setOpen(undefined)}>
                    Cancel
                  </Button>
                </>
              }
            >
              {error && <Notice tone="danger">{error}</Notice>}
            </Dialog>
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
