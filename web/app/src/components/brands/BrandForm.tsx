// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type NewPasskeys } from "@innkeeper/api";
import { Button, cx, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** What a brand is called, and where it is. */
export function BrandForm({
  brand,
  resellerId = "",
  addresses = [],
  onDone,
  onCancel,
}: {
  brand?: Brand;
  /** Whose a new one is to be; empty for the host's. */
  resellerId?: string;
  /** Where the address of a reseller's panel has to lead before it is taken. */
  addresses?: string[];
  onDone: (passkeys?: NewPasskeys) => Promise<void>;
  onCancel?: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState(brand?.first && !brand.nameEntered ? "" : (brand?.name ?? ""));
  const [host, setHost] = useState(brand?.host ?? "");
  const [email, setEmail] = useState(brand?.email ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const resellers = resellerId !== "" || !!brand?.resellerId;
  const moves =
    !!brand && !brand.first && host.trim().toLowerCase() !== brand.host && brand.people > 0;

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    const client = createClient(BrandService, transport);
    try {
      if (brand) {
        const at = brand.first ? "" : host;
        const { newPasskeys } = await stepUp(() =>
          client.changeBrand({ id: brand.id, name, host: at, email }),
        );
        await onDone(newPasskeys);
      } else {
        const { newPasskeys } = await stepUp(() =>
          client.createBrand({ name, host, email, resellerId }),
        );
        await onDone(newPasskeys);
      }
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      aria-label={
        brand
          ? `Names of ${brand.name || "your own"}`
          : resellerId === ""
            ? "Another brand"
            : "A name of your own"
      }
      noValidate
      className="flex flex-col gap-4"
    >
      <Field
        label="Name"
        hint={
          brand?.first
            ? "Empty for the name of the seller, as it is under Seller and taxes."
            : "What its customers know you by. It is on every page, and in the question that a browser asks for a passkey."
        }
        maxLength={60}
        autoComplete="off"
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      {!brand?.first && (
        <Field
          label="Address of its panel"
          hint={`A host name for this alone, such as panel.example.net. ${resellers ? "The" : "Its shop, its"} help pages and all links in emails are there, too.`}
          placeholder="panel.example.net"
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          value={host}
          onChange={(e) => setHost(e.target.value)}
        />
      )}
      {addresses.length > 0 && (
        <div className="flex flex-col gap-2">
          <p className="text-sm">
            Enter it first where the DNS of its domain is. It has to lead here before your customers
            go there:
          </p>
          <ul aria-label="Records to enter" className="flex flex-col gap-1 font-mono text-sm">
            {addresses.map((a) => (
              <li key={a} className="break-all">
                {host.trim() || "panel.example.net"} {a.includes(":") ? "AAAA" : "A"} {a}
              </li>
            ))}
          </ul>
        </div>
      )}
      <Field
        label="Where its customers write to"
        hint={
          resellers
            ? "An email address that they see."
            : "An email address that they see. Empty for the one that you use now."
        }
        type="email"
        autoComplete="off"
        value={email}
        onChange={(e) => setEmail(e.target.value)}
      />
      {moves && (
        <Notice tone="warning" title="Passkeys belong to an address">
          {brand.people === 1 ? "One person has" : `${brand.people} people have`} an account at{" "}
          {brand.host}. They are signed out, and get an email with a link to make a new passkey.
        </Notice>
      )}
      {!brand && resellerId !== "" && (
        <Notice tone="warning" title="Passkeys belong to an address">
          All your customers go there at once. Each of their people is signed out, and gets an email
          with a link to make a new passkey. Their projects and sites stay as they are.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className={cx("flex flex-wrap gap-2", onCancel && "justify-end")}>
        {onCancel && (
          <Button disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
        )}
        <Button type="submit" variant="primary" busy={busy}>
          {brand ? "Save" : "Add it"}
        </Button>
      </div>
    </form>
  );
}
