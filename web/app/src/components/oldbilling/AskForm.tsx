// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Checkbox, Field, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { useAction } from "../domains/useAction.ts";

/** Where a WHMCS is, and the key with which Innkeeper may ask it. */
export interface Asked {
  url: string;
  identifier: string;
  secret: string;
  inside: boolean;
}

/** The form for a key of WHMCS's interface, which may do one thing and no other. */
export function AskForm({
  name,
  may,
  hint,
  submit,
  url: was,
  inside: wasInside,
  from,
  onAsk,
  onChange,
  onDone,
}: {
  /** What the form is for, as screen readers say it. */
  name: string;
  /** The one thing that the key has to be allowed. */
  may: string;
  /** What becomes of the secret. */
  hint: string;
  submit: string;
  url: string;
  inside: boolean;
  /** The addresses from which this server asks. */
  from: string[];
  onAsk: (asked: Asked) => Promise<unknown>;
  onChange: () => Promise<unknown>;
  onDone: () => void;
}) {
  const { busy, error, run } = useAction(onChange);
  const [url, setURL] = useState(was);
  const [identifier, setIdentifier] = useState("");
  const [secret, setSecret] = useState("");
  const [inside, setInside] = useState(wasInside);
  return (
    <details open={was !== ""}>
      <summary className="cursor-pointer font-medium text-sm">Ask it…</summary>
      <form
        aria-label={name}
        className="flex max-w-prose flex-col gap-4 pt-3"
        onSubmit={(e) => {
          e.preventDefault();
          void run("ask", () => onAsk({ url, identifier, secret, inside })).then(
            (ok) => ok && onDone(),
          );
        }}
      >
        <ol className="flex list-decimal flex-col gap-1 pl-5 text-sm">
          <li>
            In WHMCS, open Configuration, System Settings, Manage API Credentials. Under{" "}
            <b>API Roles</b>, make a role that is allowed nothing but{" "}
            <code className="font-mono">{may}</code>.
          </li>
          <li>
            Under <b>API Credentials</b>, make a new one with this role.
          </li>
          <li>
            In the General Settings, under Security, let this server ask
            {from.length > 0 && (
              <>
                {" "}
                from <code className="font-mono">{from.join(", ")}</code>
              </>
            )}
            .
          </li>
        </ol>
        <Field
          label="Address of WHMCS"
          type="url"
          required
          placeholder="https://billing.example.com"
          value={url}
          onChange={(e) => setURL(e.target.value)}
        />
        <Field
          label="Identifier"
          required
          autoComplete="off"
          value={identifier}
          onChange={(e) => setIdentifier(e.target.value)}
        />
        <Field
          label="Secret"
          type="password"
          required
          autoComplete="off"
          hint={hint}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <Checkbox
          label="It may be a machine in a private network"
          hint="Such as 192.168.1.20. Without this, only addresses on the internet are asked."
          checked={inside}
          onChange={(e) => setInside(e.target.checked)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button type="submit" variant="primary" busy={busy === "ask"}>
            {submit}
          </Button>
        </div>
      </form>
    </details>
  );
}
