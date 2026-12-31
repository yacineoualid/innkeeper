// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  AdviceService,
  BackupService,
  FakesAdvice,
  MailService,
  SiteService,
} from "@innkeeper/api";
import { Button, Columns, LitDoor, Notice, PageHead, Skeleton } from "@innkeeper/ui";
import { useQueries } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { looksHarmful } from "../../lib/filechecks.ts";
import { whichNight } from "../../lib/glance.ts";
import { howSafe, looked } from "../../lib/security.ts";
import { useHelp } from "../../lib/support.ts";
import { Before, ChangedFiles, HarmfulFiles, WhatThen } from "./security/Found.tsx";
import { KeepOut } from "./security/KeepOut.tsx";
import { LookedAt, PutAway } from "./security/LookedAt.tsx";
import { type FileCheck, useFileCheck } from "./security/useFileCheck.ts";

const quiet = { retry: false } as const;

/** Of how many domains others are asked what they say of its mail. */
const mostDomains = 5;

/** For how long what to do stays there after harmful files are set aside. */
const stays = 7 * 86_400_000;

/** All that was looked at in a project, what keeps others out of it, and files that somebody left who broke in. */
export function SecuritySection({ project, canManage }: { project: Account; canManage: boolean }) {
  const projectId = project.id;
  const transport = useTransport();
  const files = useFileCheck(projectId);
  const advice = useQuery(AdviceService.method.listProjectAdvice, { projectId }, { staleTime: 0 });
  const sites = useQuery(SiteService.method.listSites, { projectId }, quiet).data?.sites;
  const versions = useQuery(SiteService.method.listPhpVersions, {}, quiet).data?.versions;
  const backups = useQuery(BackupService.method.listBackups, { accountId: projectId }, quiet).data;
  const domains =
    useQuery(MailService.method.listMail, { projectId }, quiet).data?.domains.slice(
      0,
      mostDomains,
    ) ?? [];
  const mail = useQueries({
    queries: domains.map((domain) => ({
      queryKey: ["fakes", domain.id],
      queryFn: async () => {
        const res = await createClient(MailService, transport).getMailReports({
          domainId: domain.id,
        });
        return { domain, fakes: res.advice };
      },
      staleTime: 60_000,
      ...quiet,
    })),
    combine: (all) =>
      all.flatMap((q) => (q.data && q.data.fakes !== FakesAdvice.UNSPECIFIED ? [q.data] : [])),
  });
  const helps = !!useHelp()?.offered;

  const { check } = files;
  const error = files.error ?? advice.error;
  if (error && !check && !advice.data) {
    return (
      <>
        <PageHead title="Security" />
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </>
    );
  }
  if (!check || !advice.data) {
    return (
      <>
        <PageHead title="Security" />
        <Skeleton className="h-40" />
      </>
    );
  }
  const list = advice.data.advice;
  const rows = looked({
    at: `/panel/projects/${projectId}`,
    check,
    advice: list,
    sites,
    versions,
    backups,
    mail,
  });
  const harmful = check.found.filter(looksHarmful);
  const changed = check.found.filter((f) => !looksHarmful(f));
  const justSetAside = files.aside.filter(
    (f) => f.at && Date.now() - timestampDate(f.at).getTime() < stays,
  );
  const again = async () => void (await Promise.all([advice.refetch(), files.look()]));
  const button = canManage && (
    <Button size="md" busy={files.looking} onClick={() => void again()}>
      Look again now
    </Button>
  );
  const props = { projectName: project.name, canManage, of: files };
  return (
    <>
      <PageHead title="Security" actions={harmful.length > 0 && button}>
        {files.looking && <span role="status">Looking through the files…</span>}
      </PageHead>
      {files.failed && (
        <Notice tone="danger" title="That did not work">
          {files.failed}
        </Notice>
      )}
      {files.done && <Notice tone="success">{files.done}</Notice>}
      {harmful.length > 0 ? (
        <HarmfulFiles files={harmful} helps={helps} {...props} />
      ) : (
        <Calm {...howSafe(rows, justSetAside.length > 0)} of={files} action={button} />
      )}
      <Columns beside={<KeepOut sites={sites ?? []} canManage={canManage} />}>
        {(harmful.length > 0 || justSetAside.length > 0) && (
          <WhatThen projectId={projectId} files={harmful} />
        )}
        <LookedAt
          projectId={projectId}
          rows={rows}
          changed={<ChangedFiles files={changed} {...props} />}
          canManage={canManage}
          onChange={advice.refetch}
        />
        <Before {...props} />
        <PutAway
          projectId={projectId}
          away={list.filter((a) => a.putAway)}
          canManage={canManage}
          onChange={advice.refetch}
        />
      </Columns>
    </>
  );
}

/** How it is, over all: a door with its light on, if nothing is wrong. */
function Calm({
  title,
  light,
  of: { check },
  action,
}: {
  title: string;
  light: number;
  of: FileCheck;
  action: ReactNode;
}) {
  const files = Number(check?.files ?? 0n).toLocaleString("en");
  return (
    <section
      aria-label="How it is"
      className="flex flex-wrap items-center gap-x-6 gap-y-4 rounded-xl border border-line bg-surface px-5 py-5 sm:px-6"
    >
      <LitDoor light={light} className="h-20 sm:h-24" />
      <div className="min-w-0 flex-[1_1_12rem]">
        <h2 className="text-xl font-semibold">{title}</h2>
        <p className="mt-1 text-fg-muted">
          {check?.lookedAt
            ? `We looked at ${files} files, ${whichNight({ startedAt: check.lookedAt })}, and at all that is below.`
            : "We look through the files each night, and at all that is below."}
        </p>
      </div>
      {action}
    </section>
  );
}
