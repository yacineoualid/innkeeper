// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type CurrentLook, CustomerService } from "@innkeeper/api";
import { Button } from "@innkeeper/ui";
import { Eye } from "lucide-react";
import { useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { leaveLook } from "../../lib/look.ts";

/** Says whose panel a member of the staff looks at, and ends that. */
export function LookBar({
  look,
  onLeave = leaveLook,
}: {
  look: CurrentLook;
  onLeave?: () => void;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);

  async function end() {
    setBusy(true);
    try {
      await createClient(CustomerService, transport).endLook({ id: look.id });
    } catch {
      // It ends by itself within the hour, and this tab leaves it now.
    }
    onLeave();
  }

  return (
    <section
      aria-label="You look as a customer"
      className="sticky top-0 z-10 flex flex-wrap items-center justify-center gap-x-4 gap-y-2 bg-accent px-4 py-2 text-sm text-on-accent"
    >
      <p className="flex items-center gap-2">
        <Eye aria-hidden size={16} className="shrink-0" />
        <span>
          You see the panel as <strong>{look.customerName}</strong> does, and can change nothing.
          Until {formatTime(look.endsAt)}, in this tab only.
        </span>
      </p>
      <Button size="sm" busy={busy} onClick={() => void end()}>
        Back to the console
      </Button>
    </section>
  );
}
