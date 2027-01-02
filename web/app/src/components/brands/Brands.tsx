// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type NewPasskeys } from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  Notice,
  PageHead,
  Rule,
  Rules,
  Skeleton,
  Switch,
  Under,
} from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { firmName, useFirms } from "../../lib/firm.tsx";
import { formatTime, sentence } from "../../lib/format.ts";
import { useReseller } from "../../lib/resellers.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { BrandEmails, sentFrom } from "./BrandEmails.tsx";
import { BrandForm } from "./BrandForm.tsx";
import { BrandLook } from "./BrandLook.tsx";
import { BrandNameServers } from "./BrandNameServers.tsx";

/** How the host looks to its customers, under one name or several (ADR-0067). */
export function Brands() {
  const { resellerId } = useSide();
  const { data, error, refetch } = useQuery(BrandService.method.listBrands, { resellerId });
  const may = useReseller(resellerId);
  const [adding, setAdding] = useState(false);
  const [changed, setChanged] = useState<NewPasskeys>();
  const reread = async (passkeys?: NewPasskeys) => {
    setChanged(passkeys);
    await refetch();
  };
  const wrong = error ?? may.error;
  const head = (
    <PageHead
      title={resellerId === "" ? "Brands" : "Name and look"}
      actions={
        resellerId === "" &&
        data && (
          <Button onClick={() => setAdding(true)}>
            <Plus aria-hidden size={16} />
            Add a brand…
          </Button>
        )
      }
    >
      The name, the colours and the address under which your customers know you.
      {resellerId === "" &&
        " With several, one installation looks like several hosts. The console looks the same everywhere."}
    </PageHead>
  );
  if (wrong)
    return (
      <>
        {head}
        <Notice tone="danger">{errorMessage(wrong)}</Notice>
      </>
    );
  if (!data || (resellerId !== "" && !may.data))
    return (
      <>
        {head}
        <Skeleton className="h-64" />
      </>
    );
  if (resellerId !== "" && data.brands.length === 0) {
    return (
      <>
        {head}
        {may.data?.reseller?.plan?.ownBrand ? (
          <Card
            title="A name of your own"
            description="Your customers know the panel by it, at an address of yours. You sign in where you do now."
          >
            <BrandForm resellerId={resellerId} addresses={data.addresses} onDone={reread} />
          </Card>
        ) : (
          <Notice tone="info">
            Your customers know the panel by the name of your host. A name of your own is not in
            what you may have: ask your host for it.
          </Notice>
        )}
      </>
    );
  }
  return (
    <>
      {head}
      {changed && <Passkeys of={changed} />}
      <ul aria-label="Brands" className="flex flex-col gap-7">
        {data.brands.map((b) => (
          <li key={b.id}>
            <OneBrand brand={b} onChange={reread} />
          </li>
        ))}
      </ul>
      <Dialog open={adding} onOpenChange={setAdding} keep title="Another brand">
        <BrandForm
          onDone={async () => {
            setAdding(false);
            await reread();
          }}
          onCancel={() => setAdding(false)}
        />
      </Dialog>
    </>
  );
}

const people = (n: number) => (n === 1 ? "One person" : `${n} people`);

/** How it goes on for people whose passkeys work no longer. */
export function Passkeys({ of: p }: { of: NewPasskeys }) {
  if (p.emailed === 0 && p.notReached.length === 0) return null;
  return (
    <Notice tone={p.notReached.length > 0 ? "warning" : "success"} title="New passkeys">
      <div className="flex flex-col gap-2">
        {p.emailed > 0 && (
          <p>
            {people(p.emailed)} {p.emailed === 1 ? "gets" : "get"} an email now, with a link to make
            a passkey at the new address.
          </p>
        )}
        {p.notReached.length > 0 && (
          <p className="break-words">
            {p.notReached.join(", ")}: nobody has shown that{" "}
            {p.notReached.length === 1 ? "this" : "these"}{" "}
            {p.notReached.length === 1 ? "address is" : "addresses are"} theirs, or no emails can be
            sent. Run <code>innkeeper-core recovery-url --email ADDRESS</code> on the server for a
            link, and give it to them.
          </p>
        )}
      </div>
    </Notice>
  );
}

type Open = "names" | "look" | "emails" | "servers" | "remove";

function OneBrand({
  brand: b,
  onChange,
}: {
  brand: Brand;
  onChange: (passkeys?: NewPasskeys) => Promise<void>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const client = createClient(BrandService, transport);
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { staff } = useSide();
  const resellers = b.resellerId !== "";
  const firm = useFirms(sells && staff && !resellers).firms.find((f) =>
    f.brands.some((x) => x.id === b.id),
  );
  const title = useId();
  const [open, setOpen] = useState<Open>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const called = b.name || "Your own";

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      setOpen(undefined);
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const change = (what: Open, name: string) => (
    <Button aria-label={`Change… ${name} of ${called}`} onClick={() => setOpen(what)}>
      Change…
    </Button>
  );
  const close = () => setOpen(undefined);

  return (
    <section aria-labelledby={title} className="flex flex-col gap-2.5">
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h2 id={title} className="text-xl font-semibold [overflow-wrap:anywhere]">
              {called}
            </h2>
            {!b.first && !b.leadsHere && <Badge tone="warning">Does not lead here</Badge>}
          </div>
          <p className="text-sm text-fg-muted">
            {b.first
              ? "This installation itself. You and your staff sign in here, and so do customers without another brand."
              : staff && resellers
                ? `Of the reseller ${b.resellerName}: their customers know the panel by it, and nobody else.`
                : undefined}
          </p>
        </div>
        {!b.first && (
          <Button
            variant="ghost"
            aria-label={`Remove… ${called}`}
            onClick={() => {
              setError(undefined);
              setOpen("remove");
            }}
          >
            Remove…
          </Button>
        )}
      </div>
      <Under>
        <Rules label={`What holds for ${called}`}>
          <Rule
            name="Name and address"
            holds={
              <a href={b.url} className="break-all underline underline-offset-4">
                {b.host || b.url}
              </a>
            }
            action={
              <div className="flex flex-wrap gap-2">
                {!b.first && !b.leadsHere && (
                  <Button
                    busy={busy && !open}
                    onClick={() => void run(() => client.lookAtBrand({ id: b.id }))}
                  >
                    Look again
                  </Button>
                )}
                {change("names", "Name and address")}
              </div>
            }
            below={
              ((!b.first && !b.leadsHere) || b.problem) && (
                <div className="flex flex-col gap-3">
                  {!b.first && !b.leadsHere && <Records brand={b} />}
                  {b.problem && <Notice tone="warning">{sentence(b.problem)}</Notice>}
                </div>
              )
            }
          >
            {b.customers === 1 ? "One customer" : `${b.customers} customers`} ·{" "}
            {people(b.people).toLowerCase()} with an account
            {b.email && `. Customers write to ${b.email}`}
            {firm && `. ${firmName(firm)} sells here`}.
          </Rule>
          <Rule
            name="Colour and logo"
            holds={
              <span className="flex flex-wrap items-center gap-2.5">
                {b.face?.color && (
                  <span
                    aria-hidden
                    className="size-4 rounded-full border border-line"
                    style={{ background: b.face.color }}
                  />
                )}
                {looks(b)}
              </span>
            }
            action={change("look", "Colour and logo")}
          />
          {!b.first && (
            <Rule
              name="Emails"
              holds={sentFrom(b, staff)}
              action={change("emails", "Emails")}
              below={
                b.sender?.problem && (
                  <Notice tone="danger" title="Its emails do not go out">
                    {b.sender.problem} The last one failed {formatTime(b.sender.failedAt)}.
                  </Notice>
                )
              }
            />
          )}
          {!b.first && (
            <Rule
              name="Name servers"
              holds={
                b.nameServers.length > 0
                  ? b.nameServers.join(" and ")
                  : `They have ${staff ? "your" : "your host’s"} names`
              }
              action={change("servers", "Name servers")}
            />
          )}
          {!b.first && sells && !resellers && (
            <Rule
              name="Shop"
              holds={
                b.shopOpen
                  ? `It is open while ${firm ? `that of ${firmName(firm)}` : "yours"} is`
                  : "It is closed"
              }
              action={
                <Switch
                  label={`The shop of ${called}`}
                  hideLabel
                  checked={b.shopOpen}
                  disabled={busy}
                  onChange={(on) => void run(() => client.openShop({ id: b.id, open: on }))}
                />
              }
            />
          )}
        </Rules>
      </Under>
      {error && !open && <Notice tone="danger">{error}</Notice>}
      <Dialog
        open={open === "names"}
        onOpenChange={close}
        keep
        title={`Name and address of ${called}`}
      >
        <BrandForm
          brand={b}
          onDone={async (passkeys) => {
            close();
            await onChange(passkeys);
          }}
          onCancel={close}
        />
      </Dialog>
      <Dialog
        open={open === "look"}
        onOpenChange={close}
        keep
        title={`Colour and logo of ${called}`}
      >
        <BrandLook brand={b} onChange={() => onChange()} onClose={close} />
      </Dialog>
      <Dialog open={open === "emails"} onOpenChange={close} keep title={`Emails of ${called}`}>
        <BrandEmails brand={b} onChange={() => onChange()} onClose={close} />
      </Dialog>
      <Dialog
        open={open === "servers"}
        onOpenChange={close}
        keep
        title={`Name servers of ${called}`}
      >
        <BrandNameServers brand={b} onChange={() => onChange()} onClose={close} />
      </Dialog>
      <Dialog
        open={open === "remove"}
        onOpenChange={(now) => !now && !busy && close()}
        title={`Remove ${called}`}
        footer={
          <>
            <Button disabled={busy} onClick={close}>
              Keep it
            </Button>
            <Button
              variant="danger"
              busy={busy}
              onClick={() => void run(() => stepUp(() => client.removeBrand({ id: b.id })))}
            >
              Remove {called}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3 text-sm">
          <p>
            {resellers
              ? `Its address leads nowhere then. ${staff ? "The reseller’s" : "Your"} customers know the panel by ${staff ? "your" : "your host’s"} name again: each of their people gets an email with a link to make a new passkey.`
              : "Its address leads nowhere then. That works only once nobody belongs to it."}
          </p>
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      </Dialog>
    </section>
  );
}

/** How a brand looks, in words. */
function looks({ face }: Brand): string {
  const logo = face?.logo ? "a logo" : face?.icon ? "an icon" : "";
  if (!face?.color && !logo) return "As Innkeeper comes";
  if (!face?.color) return `Innkeeper’s colours, and ${logo} of its own`;
  return logo ? `${face.color}, and ${logo}` : `${face.color}, and no logo yet`;
}

/** What to enter where the DNS of its domain is. */
function Records({ brand: b }: { brand: Brand }) {
  return (
    <div className="flex flex-col gap-2">
      <p>
        {b.found.length > 0 && `It leads to ${b.found.join(" and ")} now. `}
        Enter {b.records.length > 1 ? "these" : "this"} where the DNS of its domain is. The first
        visitor gets it a certificate.
      </p>
      <ul aria-label="Records to enter" className="flex flex-col gap-1 font-mono text-sm">
        {b.records.map((r) => (
          <li key={r.type} className="break-all">
            {r.name} {r.type} {r.value}
          </li>
        ))}
      </ul>
      {b.lookedAt && <p className="text-sm text-fg-muted">Looked at {formatTime(b.lookedAt)}.</p>}
    </div>
  );
}
