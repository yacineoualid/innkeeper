// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService } from "@innkeeper/api";
import { Button, Checkbox, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

/** From where the emails of a brand come, in a sentence. */
export function sentFrom({ sender: s }: Brand, staff = true): string {
  if (!s)
    return `Its emails have its name, and the address that ${staff ? "yours" : "those of your host"} come from.`;
  return s.host
    ? `Its emails come from ${s.address}, through ${s.host}.`
    : `Its emails come from ${s.address}, through ${staff ? "your" : "your host’s"} relay.`;
}

/** The address and the relay for the emails of a brand (ADR-0067, decision 19). */
export function BrandEmails({
  brand: b,
  onChange,
  onClose,
}: {
  brand: Brand;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const client = createClient(BrandService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [address, setAddress] = useState(b.sender?.address ?? "");
  const [own, setOwn] = useState(!!b.sender?.host);
  const [host, setHost] = useState(b.sender?.host ?? "");
  const [port, setPort] = useState(String(b.sender?.port || 587));
  const [user, setUser] = useState(b.sender?.user ?? "");
  const [password, setPassword] = useState("");
  const [said, setSaid] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    setSaid(undefined);
    const relay = own ? { host, port: Number(port) || 0, user } : {};
    const saved = await run("save", () =>
      client.setSender({
        id: b.id,
        sender: { address, ...relay },
        password: own ? password : "",
      }),
    );
    if (saved) {
      setPassword("");
      setSaid("Saved. Send a test to see whether it arrives.");
    }
  }

  async function test() {
    setSaid(undefined);
    let to = "";
    const sent = await run("test", async () => {
      to = (await client.sendTest({ id: b.id })).address;
    });
    if (sent)
      setSaid(
        `The relay took an email to ${to}. If it does not arrive, look among the junk mail, and check that the relay may send for the domain of the address.`,
      );
  }

  return (
    <form
      onSubmit={save}
      aria-label={`Emails of ${b.name}`}
      noValidate
      className="flex flex-col gap-4"
    >
      <Field
        label="Its emails are from"
        type="email"
        autoComplete="off"
        hint={
          b.resellerId === ""
            ? "An address that the relay lets you write from. Empty for the one that yours come from, which customers then see."
            : `An address of the domain of ${b.host}, or any that a relay of its own lets you write from. Empty for the one that the emails of your host come from.`
        }
        value={address}
        onChange={(e) => setAddress(e.target.value)}
      />
      <Checkbox
        label="It has a relay of its own"
        hint={
          b.resellerId === ""
            ? "For a domain that your relay may not send for. Whoever runs the relay can read what goes through it."
            : "One on the internet. Whoever runs it can read what goes through it."
        }
        checked={own}
        onChange={(e) => setOwn(e.target.checked)}
      />
      {own && (
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field
            label="Relay"
            hint="Such as smtp.example.net."
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            value={host}
            onChange={(e) => setHost(e.target.value)}
          />
          <Field
            label="Port"
            inputMode="numeric"
            autoComplete="off"
            hint="587 or 465 at nearly all."
            value={port}
            onChange={(e) => setPort(e.target.value)}
          />
          <Field
            label="User name"
            autoComplete="off"
            hint="Leave it empty if the relay asks for no password."
            value={user}
            onChange={(e) => setUser(e.target.value)}
          />
          {user && (
            <Field
              label="Password"
              type="password"
              autoComplete="new-password"
              hint={
                b.sender?.hasPassword
                  ? "One is stored, for this relay and user name. It is never shown; type a new one to replace it."
                  : "Innkeeper keeps it sealed."
              }
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          )}
        </div>
      )}
      {b.sender?.sentAt && !b.sender.problem && (
        <p className="text-sm text-fg-muted">
          The relay last took an email {formatTime(b.sender.sentAt)}.
        </p>
      )}
      {said && <Notice tone="success">{said}</Notice>}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy === "save"} disabled={busy === "test"}>
          Save
        </Button>
        <Button busy={busy === "test"} disabled={busy === "save"} onClick={() => void test()}>
          Send a test
        </Button>
        <Button disabled={busy !== ""} onClick={onClose}>
          Close
        </Button>
      </div>
    </form>
  );
}
