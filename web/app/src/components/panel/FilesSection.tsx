// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { FilesCard } from "./Files.tsx";
import { FtpAccounts } from "./FtpAccounts.tsx";
import { Guests } from "./Guests.tsx";
import { SshKeys } from "./SshKeys.tsx";
import { TerminalCard } from "./Terminal.tsx";

/** A project's files, and all ways to them. */
export function FilesSection({ project, canManage }: { project: Account; canManage: boolean }) {
  const props = { projectId: project.id, canManage };
  return (
    <>
      <FilesCard {...props} />
      <TerminalCard {...props} />
      <SshKeys {...props} />
      <FtpAccounts {...props} projectName={project.name} nodeId={project.nodeId} />
      <Guests project={project} />
    </>
  );
}
