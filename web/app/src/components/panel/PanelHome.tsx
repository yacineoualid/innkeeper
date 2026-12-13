// SPDX-License-Identifier: AGPL-3.0-only

import {
  Badge,
  Button,
  Card,
  ChoiceGroup,
  Dialog,
  DialogClose,
  EmptyState,
  Menu,
  MenuItem,
  MenuLabel,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  Meter,
  Notice,
  SegmentedControl,
  SkeletonText,
  Spinner,
} from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import {
  ChevronDown,
  Circle,
  CircleCheck,
  Globe,
  LifeBuoy,
  Mail,
  Plus,
  Server,
  ShoppingCart,
} from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { formatMoney } from "../../lib/format.ts";
import { PrototypeNotice } from "../PrototypeNotice.tsx";
import {
  findService,
  healthBadges,
  type Invoice,
  newCustomer,
  type ServiceData,
  type ServiceId,
  type Site,
  type Step,
  sample,
  sampleToday,
  services,
  type Ticket,
  ticketBadges,
  type Usage,
} from "./sample.ts";

/** How long the prototype pretends a payment takes. */
export const paymentDelayMs = 600;

export type PanelView = "sample" | "new" | "loading" | "error";

const views: { value: PanelView; label: string }[] = [
  { value: "sample", label: "Sample customer" },
  { value: "new", label: "New customer" },
  { value: "loading", label: "Loading" },
  { value: "error", label: "Error" },
];

const dueDate = new Intl.DateTimeFormat(undefined, {
  day: "numeric",
  month: "long",
  timeZone: "UTC",
});

function formatUsage(u: Usage, value: number): string {
  if (u.unit === "count") return String(value);
  return `${value.toLocaleString(undefined, { maximumFractionDigits: 1 })} GB`;
}

/** The Customer panel home, on sample data (plan §8.3). */
export function PanelHome() {
  const [view, setView] = useState<PanelView>("sample");
  const [serviceId, setServiceId] = useState<ServiceId>("pro");
  const [paid, setPaid] = useState<string[]>([]);
  const [paying, setPaying] = useState<Invoice | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [done, setDone] = useState<string[]>([]);
  const [message, setMessage] = useState<{ tone: "info" | "success"; text: string } | null>(null);
  const service = findService(serviceId);
  const data = view === "new" ? newCustomer : sample[serviceId];

  function notYet(what: string) {
    setMessage({ tone: "info", text: `${what} is not part of this prototype.` });
  }

  // The opener is passed in: Safari does not focus a button when it is clicked.
  function startPayment(invoice: Invoice, from: HTMLElement) {
    opener.current = from;
    setMessage(null);
    setPaying(invoice);
  }

  function changeView(next: PanelView) {
    setView(next);
    setMessage(null);
  }

  return (
    <div className="flex flex-col gap-6">
      <PrototypeNotice>
        This is how the Customer panel home will work. The data is made up and nothing is saved. The
        first real screens arrive in milestone P2.
      </PrototypeNotice>
      <SegmentedControl
        legend="Show the page for"
        name="view"
        options={views}
        value={view}
        onChange={changeView}
      />

      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 ref={heading} tabIndex={-1} className="text-2xl font-semibold outline-none">
          Home
        </h1>
        {view !== "error" && (
          <ServiceSwitcher
            serviceId={serviceId}
            onChange={(id) => {
              setServiceId(id);
              setMessage(null);
            }}
          />
        )}
      </div>

      {view === "error" ? (
        <Notice
          tone="danger"
          title="Your services could not be loaded"
          action={<Button onClick={() => changeView("sample")}>Try again</Button>}
        >
          The connection to the server was lost. Check that you are online, then try again.
        </Notice>
      ) : view === "loading" ? (
        <Loading />
      ) : (
        <>
          <QuickActions onChoose={notYet} />
          {message && <Notice tone={message.tone}>{message.text}</Notice>}
          <Attention data={data} paid={paid} onPay={startPayment} />
          <div className="grid gap-6 lg:grid-cols-3">
            <div className="flex flex-col gap-6 lg:col-span-2">
              <Sites sites={data.sites} onAdd={() => notYet("Adding a site")} />
              <Card
                title="Usage"
                description={`Against your ${service.name} plan.`}
                actions={<Button onClick={() => notYet("Changing plan")}>Change plan</Button>}
              >
                <div className="grid gap-5 sm:grid-cols-2">
                  {data.usage.map((u) => (
                    <Meter
                      key={u.label}
                      label={u.label}
                      value={u.value}
                      max={u.max}
                      format={(v) => formatUsage(u, v)}
                    />
                  ))}
                </div>
              </Card>
            </div>
            <div className="flex flex-col gap-6">
              <Invoices
                invoices={data.invoices.filter((i) => !paid.includes(i.number))}
                onPay={startPayment}
              />
              <Tickets tickets={data.tickets} onOpen={() => notYet("Opening a ticket")} />
              <NextSteps
                steps={data.steps}
                done={done}
                onDo={(step) => setDone((d) => [...d, step.id])}
              />
            </div>
          </div>
          <PayDialog
            invoice={paying}
            onClose={() => setPaying(null)}
            onPaid={(invoice) => {
              setPaid((p) => [...p, invoice.number]);
              setMessage({
                tone: "success",
                text: `Invoice ${invoice.number} is paid. Thank you! The receipt is in Billing.`,
              });
            }}
            onCloseAutoFocus={(event) => {
              // Back to the button that opened it; once paid, that button is
              // gone, so to the page heading under which the message shows.
              event.preventDefault();
              const target = opener.current?.isConnected ? opener.current : heading.current;
              target?.focus();
            }}
          />
        </>
      )}
    </div>
  );
}

function ServiceSwitcher({
  serviceId,
  onChange,
}: {
  serviceId: ServiceId;
  onChange: (id: ServiceId) => void;
}) {
  const navigate = useNavigate();
  const service = findService(serviceId);
  return (
    <Menu
      align="end"
      trigger={
        <Button>
          <Server aria-hidden size={16} />
          <span className="sr-only">Service:</span> <span>{service.name}</span>{" "}
          <span className="hidden text-fg-muted sm:inline">{service.domain}</span>
          <ChevronDown aria-hidden size={16} />
        </Button>
      }
    >
      <MenuLabel>Your services</MenuLabel>
      <MenuRadioGroup value={serviceId} onChange={onChange}>
        {services.map((s) => (
          <MenuRadioItem key={s.id} value={s.id} hint={s.domain}>
            {s.name}
          </MenuRadioItem>
        ))}
      </MenuRadioGroup>
      <MenuSeparator />
      <MenuItem icon={<ShoppingCart size={16} />} onSelect={() => navigate({ to: "/store" })}>
        Order another service
      </MenuItem>
    </Menu>
  );
}

function QuickActions({ onChoose }: { onChoose: (what: string) => void }) {
  const actions: { label: string; icon: ReactNode; what: string }[] = [
    { label: "Add a site", icon: <Plus size={16} />, what: "Adding a site" },
    { label: "Create a mailbox", icon: <Mail size={16} />, what: "Creating a mailbox" },
    { label: "Add a domain", icon: <Globe size={16} />, what: "Adding a domain" },
    { label: "Get help", icon: <LifeBuoy size={16} />, what: "Opening a ticket" },
  ];
  return (
    <fieldset className="flex flex-wrap gap-2">
      <legend className="sr-only">Quick actions</legend>
      {actions.map((a) => (
        <Button key={a.label} onClick={() => onChoose(a.what)}>
          <span aria-hidden>{a.icon}</span>
          {a.label}
        </Button>
      ))}
    </fieldset>
  );
}

/** "Disk space: 96% used", or "Databases: all used" at the limit. */
function allowanceTitle(u: Usage): string {
  const ratio = u.max ? u.value / u.max : 0;
  return ratio >= 1 ? `${u.label}: all used` : `${u.label}: ${Math.floor(ratio * 100)}% used`;
}

function isOverdue(invoice: Invoice): boolean {
  return new Date(`${invoice.due}T23:59:59Z`) < sampleToday;
}

/** Things that need the customer, at the top, each with its fix. */
function Attention({
  data,
  paid,
  onPay,
}: {
  data: ServiceData;
  paid: string[];
  onPay: (invoice: Invoice, from: HTMLElement) => void;
}) {
  const overdue = data.invoices.filter((i) => isOverdue(i) && !paid.includes(i.number));
  const full = data.usage.filter((u) => u.max !== undefined && u.value / u.max >= 0.95);
  const sites = data.sites.filter((s) => s.health === "attention" || s.health === "down");
  if (overdue.length + full.length + sites.length === 0) return null;
  return (
    <section aria-labelledby="attention" className="flex flex-col gap-2">
      <h2 id="attention" className="sr-only">
        Needs your attention
      </h2>
      {overdue.map((i) => (
        <Notice
          key={i.number}
          tone="warning"
          title={`Invoice ${i.number} is overdue`}
          action={
            <Button variant="primary" onClick={(e) => onPay(i, e.currentTarget)}>
              Pay {formatMoney(i.cents)}
            </Button>
          }
        >
          It was due on {dueDate.format(new Date(i.due))}. Your sites keep running for now.
        </Notice>
      ))}
      {full.map((u) => (
        <Notice key={u.label} tone="warning" title={allowanceTitle(u)}>
          {formatUsage(u, u.value)} of {formatUsage(u, u.max ?? 0)} used. Free some up, or change
          plan for more.
        </Notice>
      ))}
      {sites.map((s) => (
        <Notice key={s.name} tone="warning" title={`${s.name} needs attention`}>
          {s.detail}
        </Notice>
      ))}
    </section>
  );
}

function Sites({ sites, onAdd }: { sites: Site[]; onAdd: () => void }) {
  return (
    <Card
      title="Sites"
      actions={
        sites.length > 0 && (
          <Button onClick={onAdd}>
            <Plus aria-hidden size={16} />
            Add a site
          </Button>
        )
      }
    >
      {sites.length === 0 ? (
        <EmptyState
          icon={<Globe size={28} />}
          title="No sites yet"
          action={
            <Button variant="primary" onClick={onAdd}>
              Add your first site
            </Button>
          }
        >
          Start from WordPress, a Git repository or an empty folder. It is online with HTTPS in
          about a minute.
        </EmptyState>
      ) : (
        <ul className="-my-2 divide-y divide-line">
          {sites.map((s) => {
            const badge = healthBadges[s.health];
            return (
              <li key={s.name} className="flex flex-wrap items-start gap-x-3 gap-y-1 py-3">
                <Globe aria-hidden size={18} className="mt-0.5 shrink-0 text-fg-muted" />
                <div className="min-w-0 flex-1">
                  <p className="font-medium break-words">{s.name}</p>
                  <p className="text-xs text-fg-muted">
                    {s.kind}. {s.detail}
                  </p>
                </div>
                <Badge tone={badge.tone}>{badge.label}</Badge>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

function Invoices({
  invoices,
  onPay,
}: {
  invoices: Invoice[];
  onPay: (invoice: Invoice, from: HTMLElement) => void;
}) {
  return (
    <Card title="Invoices due">
      {invoices.length === 0 ? (
        <p className="flex items-center gap-2 text-fg-muted">
          <CircleCheck aria-hidden size={16} className="text-success-fg" />
          Nothing to pay.
        </p>
      ) : (
        <ul className="-my-2 divide-y divide-line">
          {invoices.map((i) => (
            <li key={i.number} className="flex flex-col gap-2 py-3">
              <div className="flex items-baseline justify-between gap-3">
                <p className="min-w-0 font-medium">{i.description}</p>
                <span className="font-medium tabular-nums">{formatMoney(i.cents)}</span>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
                  {isOverdue(i) && <Badge tone="warning">Overdue</Badge>}
                  <span>
                    {i.number}, due {dueDate.format(new Date(i.due))}
                  </span>
                </div>
                <Button
                  variant="primary"
                  aria-label={`Pay ${i.number}`}
                  onClick={(e) => onPay(i, e.currentTarget)}
                >
                  Pay
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function PayDialog({
  invoice,
  onClose,
  onPaid,
  onCloseAutoFocus,
}: {
  invoice: Invoice | null;
  onClose: () => void;
  onPaid: (invoice: Invoice) => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  const [method, setMethod] = useState<"card" | "sepa">("card");
  const [busy, setBusy] = useState(false);
  const amount = invoice ? formatMoney(invoice.cents) : "";

  function pay() {
    if (!invoice) return;
    setBusy(true);
    setTimeout(() => {
      setBusy(false);
      onPaid(invoice);
      onClose();
    }, paymentDelayMs);
  }

  return (
    <Dialog
      open={invoice !== null}
      onOpenChange={(open) => !open && !busy && onClose()}
      onCloseAutoFocus={onCloseAutoFocus}
      title={`Pay invoice ${invoice?.number ?? ""}`}
      description={invoice ? `${amount} for ${invoice.description}.` : undefined}
      footer={
        <>
          <DialogClose asChild>
            <Button disabled={busy}>Cancel</Button>
          </DialogClose>
          <Button variant="primary" busy={busy} onClick={pay}>
            Pay {amount}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <ChoiceGroup
          legend="Pay with"
          name="method"
          value={method}
          onChange={setMethod}
          choices={[
            { value: "card", label: "Visa ending 4242", hint: "Expires 08/2028" },
            { value: "sepa", label: "SEPA Direct Debit", hint: "Account ending 0189" },
          ]}
        />
        <p className="text-xs text-fg-muted">Prototype: no money moves.</p>
      </div>
    </Dialog>
  );
}

function Tickets({ tickets, onOpen }: { tickets: Ticket[]; onOpen: () => void }) {
  return (
    <Card title="Open tickets">
      {tickets.length === 0 ? (
        <EmptyState
          icon={<LifeBuoy size={28} />}
          title="No open tickets"
          action={<Button onClick={onOpen}>Open a ticket</Button>}
        >
          Ask us anything about your sites, email or invoices.
        </EmptyState>
      ) : (
        <ul className="-my-2 divide-y divide-line">
          {tickets.map((t) => {
            const badge = ticketBadges[t.status];
            return (
              <li key={t.id} className="flex flex-col gap-1 py-3">
                <p className="font-medium">{t.subject}</p>
                <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
                  <Badge tone={badge.tone}>{badge.label}</Badge>#{t.id}, updated {t.updated}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

function NextSteps({
  steps,
  done,
  onDo,
}: {
  steps: Step[];
  done: string[];
  onDo: (step: Step) => void;
}) {
  const count = steps.filter((s) => done.includes(s.id)).length;
  return (
    <Card title="Next steps" description={`${count} of ${steps.length} done.`}>
      <ul className="flex flex-col gap-4">
        {steps.map((s) => {
          const isDone = done.includes(s.id);
          return (
            <li key={s.id} className="flex items-start gap-3">
              {isDone ? (
                <CircleCheck aria-hidden size={18} className="mt-0.5 shrink-0 text-success-fg" />
              ) : (
                <Circle aria-hidden size={18} className="mt-0.5 shrink-0 text-fg-muted" />
              )}
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <p className="font-medium">
                  {s.title}
                  {isDone && <span className="sr-only"> (done)</span>}
                </p>
                <p className="text-xs text-fg-muted">{s.hint}</p>
                {!isDone && (
                  <Button className="w-fit" onClick={() => onDo(s)}>
                    {s.action}
                  </Button>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

function Loading() {
  return (
    <section aria-busy="true" aria-label="Your services" className="flex flex-col gap-6">
      <Spinner label="Loading your services…" />
      <div className="grid gap-6 lg:grid-cols-3">
        <div className="flex flex-col gap-6 lg:col-span-2">
          <Card title="Sites">
            <SkeletonText lines={4} />
          </Card>
          <Card title="Usage">
            <SkeletonText lines={3} />
          </Card>
        </div>
        <div className="flex flex-col gap-6">
          <Card title="Invoices due">
            <SkeletonText lines={2} />
          </Card>
          <Card title="Open tickets">
            <SkeletonText lines={2} />
          </Card>
        </div>
      </div>
    </section>
  );
}
