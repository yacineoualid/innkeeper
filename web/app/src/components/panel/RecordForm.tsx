// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Dialog, DialogClose, Field, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import {
  cleanName,
  defaultTtl,
  emptyFields,
  fullName,
  readData,
  recordType,
  recordTypes,
  ttlChoices,
  writeData,
  type ZoneRecord,
} from "../../lib/zones.ts";

/** A form for a new record, or for one that is there. */
export function RecordForm({
  domain,
  record,
  onDone,
  onClose,
}: {
  domain: string;
  /** The record to change; undefined for a new one. */
  record?: ZoneRecord;
  onDone: (r: ZoneRecord) => void;
  onClose: () => void;
}) {
  const formId = useId();
  const [name, setName] = useState(record?.name === "@" ? "" : (record?.name ?? ""));
  const [type, setType] = useState(record?.type ?? "A");
  const [ttl, setTtl] = useState(record?.ttl ?? defaultTtl);
  const [fields, setFields] = useState(() =>
    record ? readData(record.type, record.data) : emptyFields("A"),
  );
  const [missing, setMissing] = useState(false);
  const kind = recordType(type);
  const needed = (id: string) => id !== "settings";

  function done(event: FormEvent) {
    event.preventDefault();
    // Not for the form around the dialog in the page's tree.
    event.stopPropagation();
    if (kind.fields.some((f) => needed(f.id) && !fields[f.id]?.trim())) {
      setMissing(true);
      return;
    }
    onDone({ name: cleanName(domain, name), type, ttl, data: writeData(type, fields) });
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={record ? "Change a record" : "Add a record"}
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" form={formId} variant="primary">
            {record ? "Change" : "Add"}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={done} noValidate className="flex flex-col gap-3">
        <SelectField
          label="Type"
          value={type}
          onChange={(e) => {
            setType(e.target.value);
            setFields(emptyFields(e.target.value));
            setMissing(false);
          }}
        >
          {recordTypes.map((t) => (
            <option key={t.type} value={t.type}>
              {t.type}: {t.about}
            </option>
          ))}
        </SelectField>
        <Field
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          hint={`The record is for ${fullName(domain, cleanName(domain, name))}. Leave it empty for ${domain} itself.`}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        {kind.fields.map((f) => {
          const props = {
            label: f.label,
            hint: f.hint,
            value: fields[f.id] ?? "",
            error: missing && needed(f.id) && !fields[f.id]?.trim() ? "This is needed." : undefined,
            onChange: (e: { target: { value: string } }) =>
              setFields((old) => ({ ...old, [f.id]: e.target.value })),
          };
          if (f.options) {
            return (
              <SelectField key={f.id} {...props}>
                {f.options.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </SelectField>
            );
          }
          if (f.long) {
            return (
              <TextArea
                key={f.id}
                {...props}
                rows={4}
                spellCheck={false}
                className="font-mono text-xs break-all"
              />
            );
          }
          return (
            <Field
              key={f.id}
              {...props}
              inputMode={f.number ? "numeric" : undefined}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
          );
        })}
        <SelectField
          label="Remembered for"
          value={ttl}
          onChange={(e) => setTtl(Number(e.target.value))}
          hint="The TTL: how long others may take to notice a change."
        >
          {ttlChoices(ttl).map((c) => (
            <option key={c.value} value={c.value}>
              {c.label}
            </option>
          ))}
        </SelectField>
      </form>
    </Dialog>
  );
}
