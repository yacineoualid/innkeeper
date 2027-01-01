// SPDX-License-Identifier: Apache-2.0

import { Check, Copy } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { Button, type ButtonSize, type ButtonVariant } from "./Button.tsx";

/** A button that puts a text on the clipboard, and says for a moment that it did. */
export function CopyButton({
  value,
  label,
  variant,
  size,
  className,
  look,
  children = "Copy",
}: {
  value: string;
  /** What it copies, for those who do not see what stands beside it. */
  label?: string;
  variant?: ButtonVariant;
  size?: ButtonSize;
  className?: string;
  /** The classes of another button, such as lampButton, in place of the usual look. */
  look?: string;
  children?: ReactNode;
}) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const over = setTimeout(() => setCopied(false), 4_000);
    return () => clearTimeout(over);
  }, [copied]);
  const copy = () => void navigator.clipboard.writeText(value).then(() => setCopied(true));
  const says = (
    <>
      {copied ? <Check aria-hidden size={16} /> : <Copy aria-hidden size={16} />}
      <span aria-live="polite">{copied ? "Copied" : children}</span>
    </>
  );
  if (look) {
    return (
      <button type="button" aria-label={label} className={look} onClick={copy}>
        {says}
      </button>
    );
  }
  return (
    <Button variant={variant} size={size} className={className} aria-label={label} onClick={copy}>
      {says}
    </Button>
  );
}

/** Something that nobody sees again, such as a password that was just made. */
export function ShownOnce({
  label,
  value,
  children,
}: {
  label: string;
  value: string;
  /** What to do if it is lost. */
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-1.5 rounded-xl border border-line bg-canvas p-4">
      <div className="flex items-center justify-between gap-3">
        <span className="font-medium">{label}</span>
        <CopyButton value={value} label={`Copy the ${label.replace(/^Its /, "")}`} />
      </div>
      <output
        aria-label={label}
        className="block font-mono text-xl select-all [overflow-wrap:anywhere]"
      >
        {value}
      </output>
      <p className="text-sm text-fg-muted">{children}</p>
    </div>
  );
}
