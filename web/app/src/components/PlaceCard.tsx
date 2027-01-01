// SPDX-License-Identifier: AGPL-3.0-only

import {
  Door,
  Menu,
  MenuItem,
  MenuLabel,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
} from "@innkeeper/ui";
import { ChevronsUpDown } from "lucide-react";
import { Waits } from "./MainMenu.tsx";

/** Where somebody can be: a project, or the side of a reseller. */
export interface Place {
  id: string;
  name: string;
  /** Whose it is, or of which plan. */
  detail?: string;
  /** How many things wait there. */
  waits?: number;
}

/**
 * Where one is, with its door. Whoever has several places goes from one to another here. Whoever has
 * one never reads that there could be more.
 */
export function PlaceCard({
  slim = false,
  what,
  here,
  places,
  onChoose,
  more,
}: {
  /** For the top of a phone: the name alone, on one line. */
  slim?: boolean;
  /** What the places are, such as "Your projects". */
  what: string;
  here: Place;
  places: Place[];
  onChoose: (id: string) => void;
  /** Another way from here, under the places. */
  more?: { label: string; onSelect: () => void };
}) {
  const card = slim ? (
    <span className="min-w-0 truncate text-base font-semibold">{here.name}</span>
  ) : (
    <>
      <Door name={here.name} />
      <span className="flex min-w-0 flex-1 flex-col text-start">
        <span className="truncate text-sm font-semibold">{here.name}</span>{" "}
        {here.detail && <span className="truncate text-xs text-fg-muted">{here.detail}</span>}
      </span>
    </>
  );
  // What waits elsewhere is in no entry of this menu.
  const elsewhere = places.reduce((sum, p) => sum + (p.id === here.id ? 0 : (p.waits ?? 0)), 0);
  const look = slim
    ? "flex min-h-11 min-w-0 max-w-full items-center gap-1.5 rounded-md px-2 text-start"
    : "flex w-full items-center gap-3 rounded-lg border border-line bg-surface p-2.5";
  if (places.length < 2 && !more) {
    return (
      // biome-ignore lint/a11y/useSemanticElements: a fieldset is for a form
      <div role="group" aria-label="Where you are" data-place={here.name} className={look}>
        {card}
      </div>
    );
  }
  return (
    <Menu
      trigger={
        <button
          type="button"
          data-place={here.name}
          className={`${look} ${slim ? "hover:bg-track" : "hover:border-line-strong"} focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus`}
        >
          {card}
          <Waits count={elsewhere} what="waiting in others" />
          <ChevronsUpDown aria-hidden size={16} className="shrink-0 text-fg-muted" />
          <span className="sr-only">Go to another one</span>
        </button>
      }
    >
      <MenuLabel>{what}</MenuLabel>
      <MenuRadioGroup value={here.id} onChange={onChoose}>
        {places.map((p) => (
          <MenuRadioItem key={p.id} value={p.id} hint={p.detail}>
            <span className="flex items-center gap-2">
              {p.name}
              <Waits count={p.waits} />
            </span>
          </MenuRadioItem>
        ))}
      </MenuRadioGroup>
      {more && (
        <>
          <MenuSeparator />
          <MenuItem onSelect={more.onSelect}>{more.label}</MenuItem>
        </>
      )}
    </Menu>
  );
}
