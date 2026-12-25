// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Notice } from "@innkeeper/ui";
import { useOutdated } from "../lib/version.ts";

/** Says that this page is of an older version of Innkeeper than what runs. */
export function NewVersionNotice() {
  if (!useOutdated()) return null;
  return (
    <div className="mb-6">
      <Notice
        tone="info"
        title="Innkeeper was updated"
        action={
          <Button size="sm" onClick={() => window.location.reload()}>
            Load this page again
          </Button>
        }
      >
        This page is still of the version before. What you have not saved is lost when you load it
        again.
      </Notice>
    </div>
  );
}
