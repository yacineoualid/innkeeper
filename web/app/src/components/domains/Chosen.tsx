// SPDX-License-Identifier: AGPL-3.0-only

import { Checkbox } from "@innkeeper/ui";

/** Ticks one thing in a list of many. */
export function Tick({
  label,
  id,
  chosen,
  onChoose,
  disabled = false,
}: {
  label: string;
  id: string;
  chosen: ReadonlySet<string>;
  onChoose: (ids: ReadonlySet<string>) => void;
  disabled?: boolean;
}) {
  return (
    <input
      type="checkbox"
      aria-label={label}
      disabled={disabled}
      checked={chosen.has(id)}
      onChange={(e) => {
        const next = new Set(chosen);
        if (e.target.checked) next.add(id);
        else next.delete(id);
        onChoose(next);
      }}
      className="mt-1 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-50"
    />
  );
}

/** Ticks all that are shown, or none. */
export function TickAll({
  ids,
  chosen,
  onChoose,
}: {
  /** Of those that are shown, and can be chosen. */
  ids: string[];
  chosen: ReadonlySet<string>;
  onChoose: (ids: ReadonlySet<string>) => void;
}) {
  const n = ids.filter((id) => chosen.has(id)).length;
  return (
    <Checkbox
      label={n > 0 ? `${n} chosen` : "Choose all"}
      aria-label="Choose all that are shown"
      checked={ids.length > 0 && n === ids.length}
      disabled={ids.length === 0}
      onChange={(e) => onChoose(new Set(e.target.checked ? ids : []))}
    />
  );
}
