// SPDX-License-Identifier: AGPL-3.0-only

import { PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ManyWordPresses } from "../../components/wordpress/ManyWordPresses.tsx";

export const Route = createFileRoute("/panel/wordpress")({ component: WordPressPage });

/** All WordPress sites of whoever is signed in. */
function WordPressPage() {
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="Your WordPress sites">
        In all of your projects, with their updates and known holes, the worst first.
      </PageHead>
      <ManyWordPresses />
    </div>
  );
}
