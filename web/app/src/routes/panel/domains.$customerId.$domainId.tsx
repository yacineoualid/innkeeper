// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HostingService, OwnDomainService } from "@innkeeper/api";
import { createFileRoute, Link, Navigate } from "@tanstack/react-router";
import { OwnDomainPage } from "../../components/domains/OwnDomainPage.tsx";
import { projectOf } from "../../lib/domainList.ts";
import { projectPath, sectionParams } from "../../lib/projects.ts";
import { can, customersWith, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/domains/$customerId/$domainId")({ component: Domain });

const linkClasses = "text-sm text-fg-muted underline-offset-4 hover:underline";

/**
 * One domain by its number, as emails and bills lead to it. For its owners, all about it is on one page, in their
 * project (ADR-0082); without a project, or once it has gone, it is here. The staff come here from their list.
 */
function Domain() {
  const { customerId, domainId } = Route.useParams();
  const me = useCurrentUser().data;
  const staff = !!me && isStaff(me) && !me.look;
  const own = customersWith(me, Permission.BillingManage).some((c) => c.customerId === customerId);
  const theirs = { enabled: !!me && !staff };
  const read = useQuery(
    OwnDomainService.method.readOwnDomain,
    { customerId, id: domainId },
    theirs,
  );
  const projects = useQuery(HostingService.method.listAccounts, {}, theirs);
  if (!staff) {
    if (read.isPending || projects.isPending) return <p className="text-fg-muted">Loading…</p>;
    const d = read.data?.domain;
    const project = d && projectOf(d, customerId, projects.data?.accounts ?? []);
    if (d && project) {
      return (
        <Navigate
          to={projectPath}
          params={{ ...sectionParams(project, "domains"), item: d.name }}
          replace
        />
      );
    }
  }
  return (
    <div className="flex flex-col gap-4">
      <p>
        {staff ? (
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "domains" }}
            className={linkClasses}
          >
            All domains
          </Link>
        ) : (
          <Link to="/panel/domains" className={linkClasses}>
            All that you registered
          </Link>
        )}
      </p>
      <OwnDomainPage
        key={domainId}
        customerId={customerId}
        domainId={domainId}
        canManage={own || (staff && can(me, Permission.BillingManage))}
      />
    </div>
  );
}
