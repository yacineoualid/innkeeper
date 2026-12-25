// SPDX-License-Identifier: AGPL-3.0-only

import type { OwnPort } from "@innkeeper/api";
import { Button, Field, PrimaryButton, SegmentedControl } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { emptyDraft, readDraft } from "../../lib/firewall.ts";

/** Opens a port of one's own. onAdd reports whether that went well. */
export function AddPort({
  busy,
  onAdd,
}: {
  busy: boolean;
  onAdd: (p: OwnPort) => Promise<boolean>;
}) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(emptyDraft);
  const [error, setError] = useState<string>();

  async function add(e: FormEvent) {
    e.preventDefault();
    const port = readDraft(draft);
    setError(port ? undefined : "Enter a port such as 8000, or a range such as 6000-6010.");
    if (port && (await onAdd(port))) {
      setDraft(emptyDraft);
      setOpen(false);
    }
  }

  if (!open) {
    return (
      <div>
        <Button onClick={() => setOpen(true)}>Open a port</Button>
      </div>
    );
  }
  return (
    <form
      aria-label="Open a port"
      onSubmit={(e) => void add(e)}
      className="flex flex-col gap-4 rounded-lg border border-line p-4"
    >
      <div className="flex flex-wrap items-start gap-4">
        <Field
          label="Port"
          value={draft.ports}
          onChange={(e) => setDraft({ ...draft, ports: e.target.value })}
          hint="Such as 8000, or 6000-6010."
          error={error}
          autoComplete="off"
          inputMode="numeric"
        />
        <SegmentedControl
          legend="Protocol"
          name="protocol"
          options={[
            { value: "tcp", label: "TCP" },
            { value: "udp", label: "UDP" },
          ]}
          value={draft.protocol}
          onChange={(protocol) => setDraft({ ...draft, protocol })}
        />
      </div>
      <Field
        label="Only from"
        value={draft.from}
        onChange={(e) => setDraft({ ...draft, from: e.target.value })}
        hint="Addresses or networks, such as 192.0.2.7 or 2001:db8::/32. Leave it empty for everyone."
        autoComplete="off"
        spellCheck={false}
      />
      <Field
        label="What for"
        value={draft.note}
        onChange={(e) => setDraft({ ...draft, note: e.target.value })}
        maxLength={100}
        hint="So that you know in a year why it is open."
        autoComplete="off"
      />
      <div className="flex gap-2">
        <PrimaryButton busy={busy}>Open it</PrimaryButton>
        <Button onClick={() => setOpen(false)}>Cancel</Button>
      </div>
    </form>
  );
}
