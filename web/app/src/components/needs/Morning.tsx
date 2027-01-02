// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { BackupService } from "@innkeeper/api";
import { buttonClasses, NothingNeeded, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { greeting, summary, useNeeds, waiting } from "../../lib/needs.ts";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { FirstNeeds } from "./Needs.tsx";

/** What whoever runs a host reads first: how it is, and what needs them. */
export function Morning({ actions }: { actions?: ReactNode }) {
  const me = useCurrentUser().data;
  const here = waiting(useNeeds().data?.needs);
  return (
    <>
      <PageHead title={greeting(me?.user?.name)} actions={actions}>
        {here.length > 0 && summary(here)}
      </PageHead>
      <WhatNeedsYou />
    </>
  );
}

/** The first of what waits, or that nothing does. */
export function WhatNeedsYou() {
  const { data } = useNeeds();
  if (!data) return null;
  return waiting(data.needs).length > 0 ? (
    <FirstNeeds needs={data.needs} all="/console/needs" />
  ) : (
    <Quiet away={data.needs.length} />
  );
}

/** Nothing waits. The last night is worth a word, if it went well. */
function Quiet({ away }: { away: number }) {
  const { resellerId, can } = useSide();
  const backups = useQuery(
    BackupService.method.listBackupProblems,
    {},
    { enabled: resellerId === "" && can(Permission.ProjectsRead), retry: false },
  ).data;
  const good = backups?.hasPlace && backups.problems.length === 0 && backups.projects > 0;
  return (
    <NothingNeeded
      action={
        away > 0 && (
          <Link to="/console/needs" className={buttonClasses()}>
            What you have put away
          </Link>
        )
      }
    >
      {good &&
        (backups.projects === 1
          ? "One project is backed up every night."
          : `${backups.projects} projects are backed up every night.`)}
    </NothingNeeded>
  );
}
