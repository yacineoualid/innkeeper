// SPDX-License-Identifier: AGPL-3.0-only

import { Button, ChoiceGroup, Dialog, DialogClose, Field } from "@innkeeper/ui";
import { useState } from "react";
import {
  changeOf,
  fullName,
  put,
  type Row,
  shownData,
  type Template,
  templates,
} from "../../lib/zones.ts";

/** The records for mail elsewhere, or for none: what comes, and what goes. */
export function ZoneTemplates({
  domain,
  rows,
  onUse,
  onClose,
}: {
  domain: string;
  rows: Row[];
  onUse: (rows: Row[]) => void;
  onClose: () => void;
}) {
  const [id, setId] = useState(templates[0]?.id ?? "");
  const [fields, setFields] = useState<Record<string, string>>({});
  const template = templates.find((t) => t.id === id) as Template;
  const missing = template.fields.some((f) => !f.optional && !fields[f.id]?.trim());
  const next = missing ? rows : put(rows, template.records(fields), template.replaces);
  const had = new Map(rows.map((r) => [r.key, r]));
  const adds = next.filter((r) => !had.has(r.key));
  const removes = next.filter((r) => r.removed && !had.get(r.key)?.removed);
  const drops = rows.filter((r) => !next.some((n) => n.key === r.key));
  const nothing = adds.length + removes.length + drops.length === 0;
  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title="Mail elsewhere, or none"
      description="What it takes comes to your changes. Nothing happens before you save."
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button variant="primary" disabled={missing || nothing} onClick={() => onUse(next)}>
            Add to the changes
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <ChoiceGroup
          legend="Where its mail is"
          name="template"
          choices={templates.map((t) => ({ value: t.id, label: t.label, hint: t.about }))}
          value={id}
          onChange={setId}
        />
        {template.fields.map((f) => (
          <Field
            key={f.id}
            label={f.optional ? `${f.label} (optional)` : f.label}
            hint={f.hint}
            value={fields[f.id] ?? ""}
            onChange={(e) => setFields((old) => ({ ...old, [f.id]: e.target.value }))}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
        ))}
        {!missing && nothing && <p>All of it is there already.</p>}
        <Lines label="Added" domain={domain} rows={adds} />
        <Lines label="Taken away" domain={domain} rows={[...removes, ...drops]} />
      </div>
    </Dialog>
  );
}

function Lines({ label, domain, rows }: { label: string; domain: string; rows: Row[] }) {
  if (rows.length === 0) return null;
  return (
    <div className="flex flex-col gap-1">
      <h3 className="font-medium">{label}</h3>
      <ul aria-label={label} className="flex flex-col gap-1 font-mono text-xs">
        {rows.map((r) => (
          <li key={r.key} className="break-all">
            {fullName(domain, r.record.name)} {r.record.type} {shownData(r.record)}
            {changeOf(r) === "changed" && " (changed)"}
          </li>
        ))}
      </ul>
    </div>
  );
}
