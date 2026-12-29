// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type NewPasskeys } from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { useState } from "react";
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
  if (wrong) return <Notice tone="danger">{errorMessage(wrong)}</Notice>;
  if (!data || (resellerId !== "" && !may.data)) return <p className="text-fg-muted">Loading…</p>;
  if (resellerId !== "" && data.brands.length === 0) {
    return may.data?.reseller?.plan?.ownBrand ? (
      <Card
        title="A name of your own"
        description="Your customers know the panel by it, at an address of yours. You sign in where you do now."
      >
        <BrandForm resellerId={resellerId} addresses={data.addresses} onDone={reread} />
      </Card>
    ) : (
      <Notice tone="info">
        Your customers know the panel by the name of your host. A name of your own is not in what
        you may have: ask your host for it.
      </Notice>
    );
  }
  return (
    <>
      {changed && <Passkeys of={changed} />}
      <ul aria-label="Brands" className="flex flex-col gap-6">
        {data.brands.map((b) => (
          <li key={b.id}>
            <OneBrand brand={b} onChange={reread} />
          </li>
        ))}
      </ul>
      {resellerId !== "" ? null : adding ? (
        <Card title="Another brand">
          <BrandForm
            onDone={async () => {
              setAdding(false);
              await reread();
            }}
            onCancel={() => setAdding(false)}
          />
        </Card>
      ) : (
        <div>
          <Button onClick={() => setAdding(true)}>
            <Plus aria-hidden size={16} />
            Add a brand
          </Button>
        </div>
      )}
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
  const [open, setOpen] = useState<"names" | "look" | "emails" | "servers" | "remove">();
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

  return (
    <Card
      title={called}
      description={
        b.first
          ? "This installation itself. You and your staff sign in here, and so do customers without another brand."
          : staff && resellers
            ? `Of the reseller ${b.resellerName}: their customers know the panel by it, and nobody else.`
            : undefined
      }
    >
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <a href={b.url} className="font-medium break-all underline underline-offset-4">
            {b.host || b.url}
          </a>
          {!b.first && (
            <Badge tone={b.leadsHere ? "success" : "warning"}>
              {b.leadsHere ? "Leads here" : "Does not lead here"}
            </Badge>
          )}
          <span className="text-sm text-fg-muted">
            {b.customers === 1 ? "One customer" : `${b.customers} customers`} ·{" "}
            {people(b.people).toLowerCase()} with an account
          </span>
        </div>
        {firm && <p className="text-sm break-words">{firmName(firm)} sells here.</p>}
        {b.email && <p className="text-sm break-words">Customers write to {b.email}.</p>}
        {!b.first && (
          <ul className="flex flex-col gap-1 text-sm break-words">
            <li>{sentFrom(b, staff)}</li>
            <li>
              {b.nameServers.length > 0
                ? `Its name servers are ${b.nameServers.join(" and ")}.`
                : `Its name servers have ${staff ? "your" : "your host’s"} names.`}
            </li>
            {sells && !resellers && (
              <li>
                {b.shopOpen
                  ? `Its shop is open while ${firm ? `that of ${firmName(firm)}` : "yours"} is.`
                  : "Its shop is closed."}
              </li>
            )}
          </ul>
        )}
        {b.sender?.problem && (
          <Notice tone="danger" title="Its emails do not go out">
            {b.sender.problem} The last one failed {formatTime(b.sender.failedAt)}.
          </Notice>
        )}
        {!b.first && !b.leadsHere && <Records brand={b} />}
        {b.problem && <Notice tone="warning">{sentence(b.problem)}</Notice>}
        {open === "names" ? (
          <BrandForm
            brand={b}
            onDone={async (passkeys) => {
              setOpen(undefined);
              await onChange(passkeys);
            }}
            onCancel={() => setOpen(undefined)}
          />
        ) : open === "look" ? (
          <BrandLook brand={b} onChange={() => onChange()} onClose={() => setOpen(undefined)} />
        ) : open === "emails" ? (
          <BrandEmails brand={b} onChange={() => onChange()} onClose={() => setOpen(undefined)} />
        ) : open === "servers" ? (
          <BrandNameServers
            brand={b}
            onChange={() => onChange()}
            onClose={() => setOpen(undefined)}
          />
        ) : open === "remove" ? (
          <Notice tone="warning" title={`Remove ${called}?`}>
            <div className="flex flex-col gap-3">
              <p>
                {resellers
                  ? `Its address leads nowhere then. ${staff ? "The reseller’s" : "Your"} customers know the panel by ${staff ? "your" : "your host’s"} name again: each of their people gets an email with a link to make a new passkey.`
                  : "Its address leads nowhere then. That works only once nobody belongs to it."}
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="danger"
                  busy={busy}
                  onClick={() => void run(() => stepUp(() => client.removeBrand({ id: b.id })))}
                >
                  Remove {called}
                </Button>
                <Button disabled={busy} onClick={() => setOpen(undefined)}>
                  Keep it
                </Button>
              </div>
            </div>
          </Notice>
        ) : (
          <div className="flex flex-wrap gap-2">
            <Button aria-label={`Change the names of ${called}`} onClick={() => setOpen("names")}>
              Name and address
            </Button>
            <Button aria-label={`Change the look of ${called}`} onClick={() => setOpen("look")}>
              Colour and logo
            </Button>
            {!b.first && (
              <Button
                aria-label={`Change the emails of ${called}`}
                onClick={() => setOpen("emails")}
              >
                Emails
              </Button>
            )}
            {!b.first && (
              <Button
                aria-label={`Change the name servers of ${called}`}
                onClick={() => setOpen("servers")}
              >
                Name servers
              </Button>
            )}
            {!b.first && sells && !resellers && (
              <Button
                aria-label={`${b.shopOpen ? "Close" : "Open"} the shop of ${called}`}
                busy={busy}
                onClick={() => void run(() => client.openShop({ id: b.id, open: !b.shopOpen }))}
              >
                {b.shopOpen ? "Close its shop" : "Open its shop"}
              </Button>
            )}
            {!b.first && !b.leadsHere && (
              <Button busy={busy} onClick={() => void run(() => client.lookAtBrand({ id: b.id }))}>
                Look again
              </Button>
            )}
            {!b.first && (
              <Button
                variant="ghost"
                aria-label={`Remove ${called}`}
                onClick={() => setOpen("remove")}
              >
                Remove
              </Button>
            )}
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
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
