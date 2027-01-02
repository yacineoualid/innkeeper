// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ClosingHoles } from "../../components/wordpress/ClosingHoles.tsx";
import { ManyWordPresses } from "../../components/wordpress/ManyWordPresses.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/wordpress")({ component: WordPressPage });

/** All WordPress sites here, or those of a reseller's customers. */
function WordPressPage() {
  const { can, resellerId, staff } = useSide();
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="WordPress">
        {staff ? "All WordPress sites on your servers" : "The WordPress sites of your customers"},
        with their updates and known holes, the worst first.
      </PageHead>
      {can(Permission.ProjectsRead) || (staff && can(Permission.HostingRead)) ? (
        <>
          <ManyWordPresses resellerId={resellerId} />
          {staff && can(Permission.NodesRead) && (
            <ClosingHoles canManage={can(Permission.NodesManage)} />
          )}
        </>
      ) : (
        <Notice tone="warning">Your role does not include projects.</Notice>
      )}
    </div>
  );
}
