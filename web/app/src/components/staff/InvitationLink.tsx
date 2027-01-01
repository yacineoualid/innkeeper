// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Notice } from "@innkeeper/ui";
import { Check, Copy } from "lucide-react";
import { useState } from "react";

/** The link of an invitation, which is seen only once. */
export function InvitationLink({ email, url }: { email: string; url: string }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    await navigator.clipboard.writeText(url);
    setCopied(true);
  }
  return (
    <Notice tone="info">
      <div className="flex flex-col gap-2">
        <p>
          Send this link to <strong>{email}</strong>. It works once, for 7 days, and is shown only
          now.
        </p>
        <div className="flex gap-2">
          <input
            readOnly
            aria-label="Invitation link"
            value={url}
            onFocus={(e) => e.target.select()}
            className="min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 py-1 font-mono text-xs text-fg"
          />
          <Button onClick={() => void copy()}>
            {copied ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
            {copied ? "Copied" : "Copy"}
          </Button>
        </div>
      </div>
    </Notice>
  );
}
