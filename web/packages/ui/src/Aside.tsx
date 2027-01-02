// SPDX-License-Identifier: Apache-2.0

import * as RadixDialog from "@radix-ui/react-dialog";
import { ChevronLeft, X } from "lucide-react";
import { type ReactNode, useRef } from "react";
import { cx } from "./cx.ts";
import { useWindow } from "./Kept.tsx";

/**
 * One thing of a list, opened at the side of it: the list stays where it is, and one goes on to the next. On a phone it
 * is a page of its own, with the way back at its top. Focus stays inside, Escape closes it, and focus goes back to
 * what had it.
 */
export function Aside({
  title,
  description,
  open,
  wide = false,
  onClose,
  children,
}: {
  /** Which one it is, such as a mailbox by its address. */
  title: string;
  /** What else is said of it in a few words. */
  description?: ReactNode;
  open: boolean;
  /** For something that needs the room, such as a file. */
  wide?: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  const [is, change] = useWindow(open, (to) => !to && onClose());
  const opener = useRef<Element>(undefined);
  const side = useRef<HTMLDivElement>(null);
  const was = useRef(false);
  if (is && !was.current) opener.current = document.activeElement ?? undefined;
  was.current = is;
  return (
    <RadixDialog.Root open={is} onOpenChange={change}>
      <RadixDialog.Portal>
        <RadixDialog.Overlay className="fixed inset-0 z-50 bg-black/45 max-sm:hidden" />
        <RadixDialog.Content
          ref={side}
          onEscapeKeyDown={(event) => {
            // A window that has just opened over it does not have the keys for a moment. Escape is meant for that one.
            const at = document.activeElement?.closest("[role=dialog]");
            if (at && at !== side.current) event.preventDefault();
          }}
          // It tells it from a window that asks something: keys for the whole page work here.
          data-aside=""
          className={cx(
            "fixed inset-y-0 end-0 z-50 flex w-full flex-col overflow-y-auto border-line bg-raised text-fg shadow-lg focus:outline-none max-sm:bg-canvas sm:border-s",
            wide ? "sm:w-[min(48rem,92vw)]" : "sm:w-[min(30rem,92vw)]",
          )}
          onCloseAutoFocus={(event) => {
            const back = opener.current;
            if (!(back instanceof HTMLElement) || !back.isConnected || back === document.body)
              return;
            event.preventDefault();
            back.focus();
          }}
          {...(description ? {} : { "aria-describedby": undefined })}
        >
          <div className="flex items-start gap-2 px-5 pt-5 pb-4 sm:gap-4 sm:px-6 sm:pt-6">
            <RadixDialog.Close
              aria-label="Close"
              className="grid size-11 shrink-0 place-items-center rounded-md text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus max-sm:-ms-3 max-sm:-mt-1.5 sm:order-last sm:-me-2.5 sm:-mt-1.5"
            >
              <X aria-hidden size={20} className="max-sm:hidden" />
              <ChevronLeft aria-hidden size={22} className="sm:hidden rtl:rotate-180" />
            </RadixDialog.Close>
            <div className="min-w-0 flex-1">
              <RadixDialog.Title className="text-xl font-semibold wrap-anywhere">
                {title}
              </RadixDialog.Title>
              {description && (
                <RadixDialog.Description className="mt-0.5 text-sm text-fg-muted">
                  {description}
                </RadixDialog.Description>
              )}
            </div>
          </div>
          <div className="flex flex-col gap-6 px-5 pb-[max(1.5rem,env(safe-area-inset-bottom))] text-sm sm:px-6">
            {children}
          </div>
        </RadixDialog.Content>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}
