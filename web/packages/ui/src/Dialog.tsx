// SPDX-License-Identifier: Apache-2.0

import * as RadixDialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { type ReactNode, type RefObject, useRef } from "react";
import { useWindow } from "./Kept.tsx";

/**
 * A modal dialog. Radix keeps focus inside while it is open, closes it with
 * Escape, and returns focus to what opened it. Give either a trigger, or open
 * and onOpenChange to control it.
 */
export function Dialog({
  title,
  description,
  trigger,
  open,
  onOpenChange,
  footer,
  initialFocus,
  onCloseAutoFocus,
  keep = false,
  children,
}: {
  title: string;
  /** One sentence under the title, read out when the dialog opens. */
  description?: ReactNode;
  /** The button that opens the dialog. */
  trigger?: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Buttons at the bottom; wrap the cancel button in DialogClose. */
  footer?: ReactNode;
  /** What has the focus as the dialog opens, in place of its first button. */
  initialFocus?: RefObject<HTMLElement | null>;
  /**
   * Runs as the dialog closes. Focus goes back to the trigger, or to what had it before; to send it
   * elsewhere, such as when the trigger is gone, call event.preventDefault()
   * and move it yourself.
   */
  onCloseAutoFocus?: (event: Event) => void;
  /** A click beside it does not close it: for one with something in it that is seen only once, or was typed. */
  keep?: boolean;
  children?: ReactNode;
}) {
  const [is, change] = useWindow(open, onOpenChange);
  // Radix knows only its own trigger. Without one, what had the focus as it opened gets it back.
  const opener = useRef<Element>(undefined);
  const was = useRef(false);
  if (is && !was.current) opener.current = document.activeElement ?? undefined;
  was.current = is;
  return (
    <RadixDialog.Root open={is} onOpenChange={change}>
      {trigger && <RadixDialog.Trigger asChild>{trigger}</RadixDialog.Trigger>}
      <RadixDialog.Portal>
        {/* As high as the dialogs, so that a second one covers the first. */}
        <RadixDialog.Overlay className="fixed inset-0 z-50 bg-black/45" />
        <RadixDialog.Content
          className="fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[min(32rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col gap-4 overflow-y-auto rounded-xl border border-line bg-raised p-6 text-fg shadow-lg focus:outline-none"
          onOpenAutoFocus={(event) => {
            if (!initialFocus?.current) return;
            event.preventDefault();
            initialFocus.current.focus();
          }}
          onCloseAutoFocus={(event) => {
            onCloseAutoFocus?.(event);
            const back = opener.current;
            if (event.defaultPrevented || trigger || !(back instanceof HTMLElement)) return;
            if (!back.isConnected || back === document.body) return;
            event.preventDefault();
            back.focus();
          }}
          onPointerDownOutside={keep ? (event) => event.preventDefault() : undefined}
          {...(description ? {} : { "aria-describedby": undefined })}
        >
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <RadixDialog.Title className="text-xl font-semibold wrap-anywhere">
                {title}
              </RadixDialog.Title>
              {description && (
                <RadixDialog.Description className="mt-1 text-sm text-fg-muted">
                  {description}
                </RadixDialog.Description>
              )}
            </div>
            <RadixDialog.Close
              aria-label="Close"
              className="-m-1 rounded-md p-1 text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus"
            >
              <X aria-hidden size={18} />
            </RadixDialog.Close>
          </div>
          {children && <div className="text-sm">{children}</div>}
          {footer && <div className="flex flex-wrap justify-end gap-2">{footer}</div>}
        </RadixDialog.Content>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}

/** Closes the dialog it is in: wrap a button with it (asChild). */
export const DialogClose = RadixDialog.Close;
