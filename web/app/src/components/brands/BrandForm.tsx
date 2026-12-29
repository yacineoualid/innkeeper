// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type NewPasskeys } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** What a brand is called, and where it is. */
export function BrandForm({
  brand,
  onDone,
  onCancel,
}: {
  brand?: Brand;
  onDone: (passkeys?: NewPasskeys) => Promise<void>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState(brand?.first && !brand.nameEntered ? "" : (brand?.name ?? ""));
  const [host, setHost] = useState(brand?.host ?? "");
  const [email, setEmail] = useState(brand?.email ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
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
        await stepUp(() => client.createBrand({ name, host, email }));
        await onDone();
      }
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      aria-label={brand ? `Names of ${brand.name || "your own"}` : "Another brand"}
      noValidate
      className="flex flex-col gap-4"
    >
      <Field
        label="Name"
        hint={
          brand?.first
            ? "Empty for the name of the seller, as it is under Sales."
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
          hint="A host name for this alone, such as panel.example.net. Its shop, its help pages and all links in emails are there, too."
          placeholder="panel.example.net"
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          value={host}
          onChange={(e) => setHost(e.target.value)}
        />
      )}
      <Field
        label="Where its customers write to"
        hint="An email address that they see. Empty for the one that you use now."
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
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {brand ? "Save" : "Add it"}
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
