// SPDX-License-Identifier: AGPL-3.0-only

import { Field, SelectField, TextArea } from "@innkeeper/ui";
import { defaultTtl, emptyFields, recordType, recordTypes, ttlChoices } from "../../lib/zones.ts";

/** A record while somebody enters it. */
export interface RecordDraft {
  /** Empty for the domain itself. */
  name: string;
  type: string;
  /** 0 for that of the one before, where there is such a choice. */
  ttl: number;
  fields: Record<string, string>;
}

export const newDraft = (ttl = defaultTtl): RecordDraft => ({
  name: "",
  type: "A",
  ttl,
  fields: emptyFields("A"),
});

const needed = (id: string) => id !== "settings";

/** Whether something is not entered that a record needs. */
export const isMissing = (d: RecordDraft) =>
  recordType(d.type).fields.some((f) => needed(f.id) && !d.fields[f.id]?.trim());

/** The type of a record. */
export function TypeField({ type, onChange }: { type: string; onChange: (type: string) => void }) {
  return (
    <SelectField label="Type" value={type} onChange={(e) => onChange(e.target.value)}>
      {recordTypes.map((t) => (
        <option key={t.type} value={t.type}>
          {t.type}: {t.about}
        </option>
      ))}
    </SelectField>
  );
}

/** The fields of a record, for one domain or for many. */
export function RecordFields({
  draft: d,
  onChange,
  missing,
  nameHint,
  asBefore = false,
}: {
  draft: RecordDraft;
  onChange: (draft: RecordDraft) => void;
  /** Says of each field that is needed and empty. */
  missing: boolean;
  nameHint: (name: string) => string;
  /** It can be remembered for as long as the one before it. */
  asBefore?: boolean;
}) {
  return (
    <>
      <TypeField
        type={d.type}
        onChange={(type) => onChange({ ...d, type, fields: emptyFields(type) })}
      />
      <Field
        label="Name"
        value={d.name}
        onChange={(e) => onChange({ ...d, name: e.target.value })}
        hint={nameHint(d.name)}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
      />
      {recordType(d.type).fields.map((f) => {
        const props = {
          label: f.label,
          hint: f.hint,
          value: d.fields[f.id] ?? "",
          error: missing && needed(f.id) && !d.fields[f.id]?.trim() ? "This is needed." : undefined,
          onChange: (e: { target: { value: string } }) =>
            onChange({ ...d, fields: { ...d.fields, [f.id]: e.target.value } }),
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
        value={d.ttl}
        onChange={(e) => onChange({ ...d, ttl: Number(e.target.value) })}
        hint="The TTL: how long others may take to notice a change."
      >
        {asBefore && <option value={0}>As the one before, or 1 hour</option>}
        {ttlChoices(d.ttl === 0 ? defaultTtl : d.ttl).map((c) => (
          <option key={c.value} value={c.value}>
            {c.label}
          </option>
        ))}
      </SelectField>
    </>
  );
}
