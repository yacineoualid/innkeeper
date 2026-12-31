// SPDX-License-Identifier: AGPL-3.0-only

import { cx, More, moreRow } from "@innkeeper/ui";
import type { ReactNode } from "react";

/** A line that opens what it is about below itself. */
export function Opens({
  icon,
  title,
  says,
  below,
  danger = false,
  open,
  onToggle,
  children,
}: {
  icon?: ReactNode;
  title: string;
  /** What holds now, in a few words. */
  says?: ReactNode;
  /** What goes on with it, also while it is closed. */
  below?: ReactNode;
  /** It deletes something. */
  danger?: boolean;
  open: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  return (
    <div>
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className={cx(moreRow, danger && "text-danger-fg")}
      >
        <More icon={icon} title={title}>
          {says}
        </More>
      </button>
      {below && <div className="pb-3 ps-8">{below}</div>}
      {open && <div className="pb-4">{children}</div>}
    </div>
  );
}
