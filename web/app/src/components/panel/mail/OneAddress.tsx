// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type ListMailResponse,
  type MailAddress,
  type MailDomain,
  MailService,
} from "@innkeeper/api";
import { Aside, Button, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { addressesFrom, nameOf } from "../../../lib/mail.ts";

/** Changes to whom an address leads, or a mailbox sends copies, or ends that. */
export function LeadsTo({
  domain: d,
  address,
  name,
  copies = false,
  onChange,
  onDone,
}: {
  domain: MailDomain;
  /** The one that is there; undefined if it leads nowhere yet. */
  address?: MailAddress;
  /** The whole address. */
  name: string;
  /** It has a mailbox, which keeps its mail. */
  copies?: boolean;
  onChange: () => Promise<unknown>;
  /** It is saved, or was taken away, or somebody left it as it was. */
  onDone: (gone: boolean) => void;
}) {
  const client = createClient(MailService, useTransport());
  const [to, setTo] = useState(address?.to.join("\n") ?? "");
  const [problem, setProblem] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState<"save" | "end">();

  async function run(what: "save" | "end", work: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await work();
      onDone(what === "end");
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(undefined);
  }

  function save(e: FormEvent) {
    e.preventDefault();
    const targets = addressesFrom(to);
    setProblem(targets.length > 0 ? undefined : "Enter at least one address.");
    if (targets.length === 0) return;
    void run("save", () =>
      client.saveMailAddress({ domainId: d.id, name: nameOf(name), to: targets }),
    );
  }

  return (
    <form
      aria-label={copies ? `Copies of the mail to ${name}` : `Where ${name} leads`}
      noValidate
      onSubmit={save}
      className="flex flex-col gap-3"
    >
      <TextArea
        label={copies ? "Copies go to" : "Leads to"}
        value={to}
        onChange={(e) => setTo(e.target.value)}
        hint="Whole addresses, one on each line, here or at another provider."
        error={problem}
        rows={3}
        autoCapitalize="none"
        spellCheck={false}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy === "save"} disabled={!!busy}>
          Save
        </Button>
        {address && (
          <Button
            busy={busy === "end"}
            disabled={!!busy}
            onClick={() =>
              void run("end", () =>
                client.removeMailAddress({ domainId: d.id, addressId: address.id }),
              )
            }
          >
            {copies ? "Send no copies any more" : `Remove ${name}`}
          </Button>
        )}
      </div>
    </form>
  );
}

/** An address that leads to others, at the side of the list. */
export function OneAddress({
  address: a,
  domain,
  canManage,
  onChange,
  onClose,
}: {
  address: MailAddress;
  domain: MailDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  return (
    <Aside
      open
      title={a.address}
      description="It has no mailbox: it leads to others."
      onClose={onClose}
    >
      {canManage ? (
        <LeadsTo
          domain={domain}
          address={a}
          name={a.address}
          onChange={onChange}
          onDone={onClose}
        />
      ) : (
        <p className="[overflow-wrap:anywhere]">It leads to {a.to.join(", ")}.</p>
      )}
    </Aside>
  );
}

/** A new address that leads to others. */
export function NewAddress({
  mail,
  wanted,
  called = "",
  onChange,
  onClose,
}: {
  mail: ListMailResponse;
  /** The domain with which it begins. */
  wanted?: string;
  /** What it is to be called, if somebody has said so. */
  called?: string;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => first.current?.focus(), []);
  const { domains } = mail;
  const [id, setId] = useState((domains.find((d) => d.name === wanted) ?? domains[0])?.id ?? "");
  const [name, setName] = useState(called);
  const [to, setTo] = useState("");
  const [problems, setProblems] = useState<{ name?: string; to?: string }>({});
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const d = domains.find((x) => x.id === id);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!d) return;
    const typed = name.trim().toLowerCase();
    const short = typed.endsWith(`@${d.name}`) ? nameOf(typed) : typed;
    const targets = addressesFrom(to);
    const there = mail.mailboxes.some((m) => m.address === `${short}@${d.name}`);
    const found = {
      name: !short
        ? "Enter what is before the @, such as info."
        : there
          ? "That is a mailbox. Open it to have copies of its mail sent on."
          : undefined,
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
      await onChange();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Aside
      open
      title="An address that leads to others"
      description="Such as info@, for one or more people, here or at another provider."
      onClose={onClose}
    >
      {!d ? (
        <p>There has to be a domain with mail here first. It gets that with its first mailbox.</p>
      ) : (
        <form
          aria-label="New address"
          noValidate
          onSubmit={(e) => void save(e)}
          className="flex flex-col gap-4"
        >
          <div className="grid items-start gap-2.5 sm:grid-cols-2">
            <Field
              ref={first}
              label="Name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              error={problems.name}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
            <SelectField label="Domain" value={id} onChange={(e) => setId(e.target.value)}>
              {domains.map((x) => (
                <option key={x.id} value={x.id}>
                  @{x.name}
                </option>
              ))}
            </SelectField>
          </div>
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
              Add the address
            </Button>
            <Button disabled={busy} onClick={onClose}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </Aside>
  );
}

/** Who gets the mail to addresses under a domain that nobody has made. */
export function TheRest({
  domain: d,
  mail,
  canManage,
  onChange,
}: {
  domain: MailDomain;
  mail: ListMailResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const all = [
    ...new Set(
      [...mail.mailboxes, ...mail.addresses]
        .filter((a) => a.domainId === d.id)
        .map((a) => a.address),
    ),
  ];

  async function set(to: string) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(MailService, transport).setRest({ domainId: d.id, to });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (!canManage) {
    return (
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
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <SelectField
        label="All other addresses"
        hint="With all of them in one mailbox, typing errors arrive, and a good deal of spam."
        value={d.rest}
        disabled={busy}
        onChange={(e) => void set(e.target.value)}
      >
        <option value="">Refuse them (recommended)</option>
        {all.map((a) => (
          <option key={a} value={a}>
            To {a}
          </option>
        ))}
        {d.rest && !all.includes(d.rest) && <option value={d.rest}>To {d.rest}</option>}
      </SelectField>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
