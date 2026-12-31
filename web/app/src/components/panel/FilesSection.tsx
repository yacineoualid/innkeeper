// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { Button, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { FilePlus, FolderPlus, Upload } from "lucide-react";
import { useState } from "react";
import { projectPath, sectionParams } from "../../lib/projects.ts";
import { SectionRow, sectionClasses } from "../SectionRow.tsx";
import { FileBrowser, type HeadActions } from "./files/FileBrowser.tsx";
import { OtherWays } from "./files/OtherWays.tsx";
import { Guests } from "./Guests.tsx";

/** What stands in the address for the other ways to the files. */
const ways = "ways";

/** A project's files, and all other ways to them. item is "ways" for those. */
export function FilesSection({
  project,
  canManage,
  item,
}: {
  project: Account;
  canManage: boolean;
  item?: string;
}) {
  const others = item === ways;
  // The server is asked for the files once somebody looks at them.
  const [looked, setLooked] = useState(!others);
  if (!others && !looked) setLooked(true);
  const tab = (label: string, to?: string) => (
    <li>
      <Link
        to={projectPath}
        params={{ ...sectionParams(project.id, "files"), item: to }}
        activeOptions={{ exact: true }}
        aria-current={item === to ? "page" : undefined}
        className={sectionClasses(item === to)}
      >
        {label}
      </Link>
    </li>
  );
  const head = (actions?: HeadActions) => (
    <>
      <PageHead
        title="Files"
        actions={
          actions && (
            <>
              <Button size="md" onClick={() => actions.onNew("new-folder")}>
                <FolderPlus aria-hidden size={16} />
                New folder
              </Button>
              <Button size="md" onClick={() => actions.onNew("new-file")}>
                <FilePlus aria-hidden size={16} />
                New file
              </Button>
              <Button variant="primary" size="md" onClick={actions.onUpload}>
                <Upload aria-hidden size={16} />
                Upload
              </Button>
            </>
          )
        }
      />
      {canManage && (
        <SectionRow label="Ways to the files" current={item ?? "files"}>
          {tab("Files")}
          {tab("Other ways in", ways)}
        </SectionRow>
      )}
    </>
  );
  // Whoever only looks on has no business in the files, and sees who gets in.
  if (!canManage) {
    return (
      <>
        {head()}
        <OtherWays project={project} canManage={false} />
        <Guests project={project} />
      </>
    );
  }
  return (
    <>
      {/* Uploads go on while somebody looks at the other tab. */}
      {looked && (
        <div hidden={others} className="flex flex-col gap-6 [&[hidden]]:hidden">
          <FileBrowser projectId={project.id} head={others ? () => null : head} />
        </div>
      )}
      {others && (
        <>
          {head()}
          <OtherWays project={project} canManage />
          <Guests project={project} />
        </>
      )}
    </>
  );
}
