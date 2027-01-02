// SPDX-License-Identifier: Apache-2.0

import * as RadixMenu from "@radix-ui/react-dropdown-menu";
import { Check } from "lucide-react";
import type { ReactNode } from "react";
import { cx } from "./cx.ts";

const item =
  "flex cursor-default select-none items-center gap-2.5 rounded-md px-3 py-2 text-sm outline-none data-[disabled]:opacity-60 data-[highlighted]:bg-primary-soft forced-colors:data-[highlighted]:outline-2 pointer-coarse:min-h-11";

/**
 * A menu that opens from a button. Radix handles the arrow keys, typing to
 * jump to an item, Escape and focus. The trigger must be a button; it also
 * names the menu, as the WAI-ARIA menu button pattern says.
 */
export function Menu({
  trigger,
  align = "start",
  children,
}: {
  trigger: ReactNode;
  align?: "start" | "end";
  children: ReactNode;
}) {
  return (
    <RadixMenu.Root>
      <RadixMenu.Trigger asChild>{trigger}</RadixMenu.Trigger>
      <RadixMenu.Portal>
        <RadixMenu.Content
          align={align}
          sideOffset={6}
          className="z-50 min-w-56 rounded-lg border border-line bg-raised p-1.5 text-fg shadow-lg"
        >
          {children}
        </RadixMenu.Content>
      </RadixMenu.Portal>
    </RadixMenu.Root>
  );
}

/** An action in a menu, or a way to another page. A danger item is for destructive actions. */
export function MenuItem({
  icon,
  danger,
  disabled,
  href,
  lang,
  onSelect,
  children,
}: {
  /** Leads there, as a link does. */
  href?: string;
  /** The language of the words, if it is not that of the page. */
  lang?: string;
  icon?: ReactNode;
  danger?: boolean;
  disabled?: boolean;
  onSelect?: () => void;
  children: ReactNode;
}) {
  const inside = (
    <>
      {icon && (
        <span aria-hidden className="text-fg-muted">
          {icon}
        </span>
      )}
      {children}
    </>
  );
  return (
    <RadixMenu.Item
      asChild={href !== undefined}
      disabled={disabled}
      onSelect={onSelect}
      lang={lang}
      className={cx(item, danger && "text-danger-fg")}
    >
      {href === undefined ? inside : <a href={href}>{inside}</a>}
    </RadixMenu.Item>
  );
}

/** A heading inside a menu. */
export function MenuLabel({ children }: { children: ReactNode }) {
  return (
    <RadixMenu.Label className="px-3 pt-2 pb-1 text-xs font-medium text-fg-muted">
      {children}
    </RadixMenu.Label>
  );
}

export function MenuSeparator() {
  return <RadixMenu.Separator className="my-1 h-px bg-line" />;
}

/** A set of menu items of which one is chosen, such as the current service. */
export function MenuRadioGroup<T extends string>({
  value,
  onChange,
  children,
}: {
  value: T;
  onChange: (value: T) => void;
  children: ReactNode;
}) {
  return (
    <RadixMenu.RadioGroup value={value} onValueChange={(v) => onChange(v as T)}>
      {children}
    </RadixMenu.RadioGroup>
  );
}

export function MenuRadioItem({
  value,
  hint,
  children,
}: {
  value: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <RadixMenu.RadioItem value={value} className={cx(item, "relative ps-9")}>
      <RadixMenu.ItemIndicator className="absolute start-3">
        <Check aria-hidden size={14} />
      </RadixMenu.ItemIndicator>
      <span className="flex flex-col">
        <span>{children}</span>
        {hint && <span className="text-xs text-fg-muted">{hint}</span>}
      </span>
    </RadixMenu.RadioItem>
  );
}
