// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { FtpAccounts } from "../FtpAccounts.tsx";
import { SshKeys } from "../SshKeys.tsx";
import { TerminalCard } from "../Terminal.tsx";

/** The ways to a project's files other than the browser: a program, a key, and the command line (ADR-0082). */
export function OtherWays({ project, canManage }: { project: Account; canManage: boolean }) {
  const props = { projectId: project.id, canManage };
  return (
    <div className="grid items-start gap-4.5 md:grid-cols-2 2xl:grid-cols-3">
      <FtpAccounts {...props} projectName={project.name} nodeId={project.nodeId} />
      <SshKeys {...props} />
      <TerminalCard {...props} />
    </div>
  );
}
