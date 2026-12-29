// SPDX-License-Identifier: AGPL-3.0-only

import type { Brand } from "@innkeeper/api";
import { Checkbox } from "@innkeeper/ui";
import { useAllBrands } from "./CustomerBrand.tsx";

const called = (b?: Brand) => b?.name || "Your own";

/** For which brands something is, in a few words; undefined if there is only one, or if it is for all. */
export function useForBrands(): (ids: string[]) => string | undefined {
  const brands = useAllBrands();
  return (ids) =>
    brands && ids.length > 0
      ? `for ${ids.map((id) => (brands.some((b) => b.id === id) ? called(brands.find((b) => b.id === id)) : "a brand that is gone")).join(" and ")}`
      : undefined;
}

/**
 * For the people of which brands something is that the staff write (ADR-0067, decision 22). None is for
 * all. There is nothing to choose with a single brand.
 */
export function ForBrands({
  value,
  onChange,
  disabled = false,
}: {
  value: string[];
  onChange: (ids: string[]) => void;
  disabled?: boolean;
}) {
  const brands = useAllBrands();
  if (!brands) return null;
  // One that was taken away stays in the list until somebody takes it out.
  const gone = value.filter((id) => !brands.some((b) => b.id === id));
  return (
    <fieldset disabled={disabled} className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">For which brands</legend>
      <Checkbox
        label="All of them"
        hint="Then it should not name one of them."
        checked={value.length === 0}
        onChange={(e) => onChange(e.target.checked ? [] : brands.map((b) => b.id))}
      />
      {value.length > 0 &&
        [
          ...brands.map((b) => [b.id, called(b)] as const),
          ...gone.map((id) => [id, "A brand that is gone"] as const),
        ].map(([id, name]) => (
          <div key={id} className="ml-6">
            <Checkbox
              label={name}
              checked={value.includes(id)}
              // The last one stays: none would be all.
              disabled={value.length === 1 && value.includes(id)}
              onChange={(e) =>
                onChange(e.target.checked ? [...value, id] : value.filter((x) => x !== id))
              }
            />
          </div>
        ))}
    </fieldset>
  );
}
