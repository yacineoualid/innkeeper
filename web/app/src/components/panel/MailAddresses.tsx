// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type MailAddress, type Mailbox, type MailDomain, MailService } from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import type { Asked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { addressesFrom, nameOf } from "../../lib/mail.ts";

/** Addresses that lead to others, and who gets what is left. */
export function MailAddresses({
  domain: d,
  asked,
  mailboxes,
  addresses,
  canManage,
  onChange,
}: {
  domain: MailDomain;
  /** Somebody came to add one, perhaps with a name that they have said. */
  asked?: Asked;
  mailboxes: Mailbox[];
  addresses: MailAddress[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [form, setForm] = useState<MailAddress | "new" | undefined>(
    asked && canManage ? "new" : undefined,
  );
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const client = createClient(MailService, transport);

  async function run(what: string, work: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await work();
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const boxes = new Set(mailboxes.map((m) => m.address));
  const all = [...new Set([...mailboxes, ...addresses].map((a) => a.address))];
  return (
    <Card
      title="Addresses that lead to others"
      description="Such as info@, for one or more people, here or at another provider. One with the name of a mailbox sends copies of its mail on."
      actions={
        canManage &&
        !form && (
          <Button onClick={() => setForm("new")}>
            <Plus aria-hidden size={16} />
            Add an address
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {form && (
          <AddressForm
            key={form === "new" ? "new" : form.id}
            domain={d}
            called={asked?.fill}
            address={form === "new" ? undefined : form}
            onCancel={() => setForm(undefined)}
            onSaved={async () => {
              await onChange();
              setForm(undefined);
            }}
          />
        )}
        {addresses.length === 0 && !form && (
          <p className="text-fg-muted">There are none under {d.name}.</p>
        )}
        {addresses.length > 0 && (
          <ul aria-label={`Addresses of ${d.name}`} className="divide-y divide-line">
            {addresses.map((a) => (
              <li key={a.id} className="flex flex-wrap items-start justify-between gap-3 py-3">
                <div className="min-w-48 flex-1">
                  <h3 className="font-medium break-all">{a.address}</h3>
                  <p className="break-words text-fg-muted">
                    {boxes.has(a.address) ? "to its mailbox, and copies to" : "to"}{" "}
                    {a.to.join(", ")}
                  </p>
                </div>
                {canManage && (
                  <div className="flex flex-wrap gap-2">
                    <Button aria-label={`Change ${a.address}`} onClick={() => setForm(a)}>
                      Change
                    </Button>
                    <Button
                      aria-label={`Remove ${a.address}`}
                      busy={busy === a.id}
                      onClick={() =>
                        void run(a.id, () =>
                          client.removeMailAddress({ domainId: d.id, addressId: a.id }),
                        )
                      }
                    >
                      Remove
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
        <div className="border-t border-line pt-4">
          {canManage ? (
            <SelectField
              label="All other addresses"
              hint="With all of them in one mailbox, typing errors arrive, and a good deal of spam."
              value={d.rest}
              disabled={busy === "rest"}
              onChange={(e) => {
                const to = e.target.value;
                void run("rest", () => client.setRest({ domainId: d.id, to }));
              }}
            >
              <option value="">Refuse them (recommended)</option>
              {all.map((a) => (
                <option key={a} value={a}>
                  To {a}
                </option>
              ))}
              {d.rest && !all.includes(d.rest) && <option value={d.rest}>To {d.rest}</option>}
            </SelectField>
          ) : (
            <p>
              Mail to all other addresses{" "}
              {d.rest ? (
                <>
                  goes to <span className="break-all">{d.rest}</span>.
                </>
              ) : (
                "is refused."
              )}
            </p>
          )}
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

function AddressForm({
  domain: d,
  called = "",
  address,
  onCancel,
  onSaved,
}: {
  domain: MailDomain;
  /** The name with which a new one begins. */
  called?: string;
  /** The one that is changed, or undefined for a new one. */
  address?: MailAddress;
  onCancel: () => void;
  onSaved: () => Promise<void>;
}) {
  const transport = useTransport();
  const [name, setName] = useState(address ? nameOf(address.address) : called);
  const [to, setTo] = useState(address?.to.join("\n") ?? "");
  const [problems, setProblems] = useState<{ name?: string; to?: string }>({});
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    const typed = name.trim().toLowerCase();
    const short = typed.endsWith(`@${d.name}`) ? nameOf(typed) : typed;
    const targets = addressesFrom(to);
    const found = {
      name: short ? undefined : "Enter what is before the @, such as info.",
      to: targets.length > 0 ? undefined : "Enter at least one address.",
    };
    setProblems(found);
    setError(undefined);
    if (found.name || found.to) return;
    setBusy(true);
    try {
      await createClient(MailService, transport).saveMailAddress({
        domainId: d.id,
        name: short,
        to: targets,
      });
      await onSaved();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={address ? `Change ${address.address}` : "New address"}
      noValidate
      onSubmit={(e) => void save(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <h3 className="font-medium break-all">{address ? address.address : "Add an address"}</h3>
      {!address && (
        <Field
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          hint={`Before @${d.name}, such as info.`}
          error={problems.name}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
      )}
      <TextArea
        label="Leads to"
        value={to}
        onChange={(e) => setTo(e.target.value)}
        hint="Whole addresses, one on each line."
        error={problems.to}
        rows={3}
        autoCapitalize="none"
        spellCheck={false}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {address ? "Save" : "Add the address"}
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
