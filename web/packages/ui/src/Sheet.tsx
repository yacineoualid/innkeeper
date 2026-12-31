// SPDX-License-Identifier: Apache-2.0

import * as RadixDialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import type { ReactNode } from "react";

/**
 * A dialog that comes up from the bottom of a phone, for what has no room on the page, such as the
 * whole menu. Focus stays inside, and Escape or a touch beside it closes it.
 */
export function Sheet({
  title,
  trigger,
  open,
  onOpenChange,
  children,
}: {
  title: string;
  /** The button that opens it. */
  trigger: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
}) {
  return (
    <RadixDialog.Root open={open} onOpenChange={onOpenChange}>
      <RadixDialog.Trigger asChild>{trigger}</RadixDialog.Trigger>
      <RadixDialog.Portal>
        <RadixDialog.Overlay className="fixed inset-0 z-50 bg-black/45" />
        <RadixDialog.Content
          aria-describedby={undefined}
          className="fixed inset-x-0 bottom-0 z-50 flex max-h-[88dvh] flex-col rounded-t-xl border-t border-line bg-side text-fg shadow-lg focus:outline-none"
        >
          <div className="flex items-center justify-between gap-4 px-5 pt-4 pb-2">
            <RadixDialog.Title className="text-lg font-semibold">{title}</RadixDialog.Title>
            <RadixDialog.Close
              aria-label="Close"
              className="-me-2 grid size-11 place-items-center rounded-md text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
            >
              <X aria-hidden size={20} />
            </RadixDialog.Close>
          </div>
          <div className="overflow-y-auto px-3 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
            {children}
          </div>
        </RadixDialog.Content>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}
