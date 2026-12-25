// SPDX-License-Identifier: AGPL-3.0-only

import type { LimitKind } from "@innkeeper/api";
import { Field, SelectField } from "@innkeeper/ui";
import { type LimitInfo, limitKinds, type PlanDraft } from "../../lib/plans.ts";

/** One limit as a field of a form. */
export function LimitField({
  info,
  plan,
  value,
  onChange,
}: {
  info: LimitInfo;
  /** What the project's plan says, for an exception from it. */
  plan?: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const says = plan && `The plan says: ${plan}.`;
  if (info.choice) {
    return (
      <SelectField
        label={info.label}
        hint={[says, info.hint].filter(Boolean).join(" ") || undefined}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="yes">Allowed</option>
        <option value="no">Not allowed</option>
      </SelectField>
    );
  }
  return (
    <Field
      label={info.label}
      hint={[says, info.hint, !info.required && "Empty for no limit."].filter(Boolean).join(" ")}
      type="number"
      inputMode={info.fractions ? "decimal" : "numeric"}
      step={info.fractions ? "any" : 1}
      min={info.min}
      max={info.max}
      required={info.required}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  );
}

/** All limits of a plan, or of a project without one. */
export function PlanFields({
  legend,
  kinds = limitKinds,
  draft,
  onChange,
}: {
  legend: string;
  kinds?: LimitInfo[];
  draft: PlanDraft;
  onChange: (draft: PlanDraft) => void;
}) {
  const set = (kind: LimitKind) => (value: string) => onChange({ ...draft, [kind]: value });
  return (
    <fieldset>
      <legend className="mb-2 text-sm font-medium">{legend}</legend>
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {kinds.map((info) => (
          <LimitField
            key={info.kind}
            info={info}
            value={draft[info.kind] ?? (info.choice ? "yes" : "")}
            onChange={set(info.kind)}
          />
        ))}
      </div>
    </fieldset>
  );
}
