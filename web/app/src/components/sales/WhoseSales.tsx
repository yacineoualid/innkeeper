// SPDX-License-Identifier: AGPL-3.0-only

import type { SellingFirm } from "@innkeeper/api";
import { Menu, MenuLabel, MenuRadioGroup, MenuRadioItem } from "@innkeeper/ui";
import { ChevronDown } from "lucide-react";
import { firmName } from "../../lib/firm.tsx";
import { BesideTabs } from "../BesideTabs.tsx";

/** Whose sales one looks at, said once for all pages about money (ADR-0084). Only if several firms sell here. */
export function WhoseSales({
  firms,
  firm,
  onChoose,
}: {
  firms: SellingFirm[];
  firm: SellingFirm;
  onChoose: (id: string) => void;
}) {
  return (
    <BesideTabs>
      <Menu
        align="end"
        trigger={
          <button
            type="button"
            className="inline-flex min-h-9 max-w-full items-center gap-2 rounded-md border border-line px-3 text-sm hover:border-line-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus pointer-coarse:min-h-11"
          >
            <span className="shrink-0 text-fg-muted">Sales of</span>{" "}
            <span className="truncate font-semibold">{firmName(firm)}</span>
            <ChevronDown aria-hidden size={16} className="shrink-0 text-fg-muted" />
          </button>
        }
      >
        <MenuLabel>Each has its own products, bills, books and settings.</MenuLabel>
        <MenuRadioGroup value={firm.id} onChange={onChoose}>
          {firms.map((f) => (
            <MenuRadioItem key={f.id} value={f.id}>
              {firmName(f)}
            </MenuRadioItem>
          ))}
        </MenuRadioGroup>
      </Menu>
    </BesideTabs>
  );
}
