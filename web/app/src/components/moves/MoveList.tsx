// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListMovesResponse,
  type Move,
  type Archive as MoveArchive,
  MoveService,
  MoveState,
  type ServerFolder,
} from "@innkeeper/api";
import { Badge, Button, Card, Dialog, DialogClose, EmptyState, Notice } from "@innkeeper/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { FolderInput } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeMove, goesOn } from "../../lib/moves.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { useAction } from "../domains/useAction.ts";

/** The archives that lie on the servers, and what became of others (ADR-0060). */
export function MoveList() {
  const { data, error, isPending, refetch } = useQuery(
    MoveService.method.listMoves,
    {},
    { refetchInterval: (query) => (query.state.data?.moves.some(goesOn) ? 2_000 : 30_000) },
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  // A look that nobody went on with is shown beside its archive. An account of an old server is
  // on that one's page.
  const begun = data.moves.filter((m) => m.projectId !== "" && !m.oldServerId);
  return (
    <>
      {data.folders.length === 0 && (
        <EmptyState icon={<FolderInput size={28} />} title="No server for websites yet">
          Accounts come to a server that has websites. Add one under Servers first.
        </EmptyState>
      )}
      {data.folders.map((f) => (
        <Folder key={f.nodeId} folder={f} all={data} onChange={refetch} />
      ))}
      {begun.length > 0 && (
        <Card title="Moved here">
          <ul aria-label="Moved here" className="divide-y divide-line">
            {begun.map((m) => (
              <li
                key={m.id}
                className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1 py-3"
              >
                <div className="min-w-0">
                  <Link
                    to="/console/moves/$moveId"
                    params={{ moveId: m.id }}
                    className="font-medium break-words underline-offset-4 hover:underline"
                  >
                    {m.projectName}
                  </Link>
                  <p className="text-xs break-words text-fg-muted">
                    {[
                      m.domain,
                      m.archive,
                      formatTime(m.startedAt ?? m.createdAt),
                      m.brought ? "brought by its customer" : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                </div>
                <State move={m} />
              </li>
            ))}
          </ul>
        </Card>
      )}
    </>
  );
}

export function State({ move }: { move: Move }) {
  const { label, tone } = describeMove(move);
  return <Badge tone={tone}>{label}</Badge>;
}

const open = [
  MoveState.LOOKING,
  MoveState.LOOKED,
  MoveState.UNUSABLE,
  MoveState.MOVING,
  MoveState.FAILED,
  MoveState.MOVED,
];

function Folder({
  folder: f,
  all,
  onChange,
}: {
  folder: ServerFolder;
  all: ListMovesResponse;
  onChange: () => Promise<unknown>;
}) {
  const moveOf = (a: MoveArchive) =>
    all.moves.find(
      (m) => !m.brought && m.nodeId === f.nodeId && m.archive === a.name && open.includes(m.state),
    );
  return (
    <Card
      title={all.folders.length === 1 ? "Archives" : `Archives on ${f.nodeName}`}
      description={
        f.folder && (
          <>
            They lie in <code className="break-all">{f.folder}</code> on {f.nodeName}.
          </>
        )
      }
    >
      {f.problem && <Notice tone="warning">{f.problem}</Notice>}
      {!f.problem && f.archives.length === 0 && (
        <EmptyState icon={<FolderInput size={28} />} title="No archives there">
          Make a full backup of an account in cPanel, or with{" "}
          <code className="whitespace-nowrap">pkgacct</code> as the root user of the old server.
          Then copy it into this folder, such as with <code>scp</code>.
        </EmptyState>
      )}
      {f.archives.length > 0 && (
        <ul aria-label={`Archives on ${f.nodeName}`} className="divide-y divide-line">
          {f.archives.map((a) => (
            <Row key={a.name} node={f.nodeId} archive={a} move={moveOf(a)} onChange={onChange} />
          ))}
        </ul>
      )}
      {f.more && (
        <p className="mt-3 text-fg-muted">There are more than are shown here. Move some first.</p>
      )}
    </Card>
  );
}

function Row({
  node,
  archive: a,
  move: m,
  onChange,
}: {
  node: string;
  archive: MoveArchive;
  move: Move | undefined;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MoveService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(onChange);
  const [deleting, setDeleting] = useState(false);

  const showIt = m?.projectId ? "Show the move" : "Show the list";
  async function look() {
    let id = "";
    await run(
      "look",
      async () => {
        const res = await client.lookIntoArchive({ nodeId: node, archive: a.name });
        id = res.move?.id ?? "";
      },
      () => navigate({ to: "/console/moves/$moveId", params: { moveId: id } }),
    );
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <p className="font-medium break-all">{a.name}</p>
          <p className="text-xs text-fg-muted">
            {[
              a.folder ? "a folder" : formatBytes(a.bytes),
              ...(a.parts > 1 ? [`in ${a.parts} parts`] : []),
              ...(a.modifiedAt ? [formatTime(a.modifiedAt)] : []),
              ...(m?.accountName ? [`${m.accountName}, ${m.domain}`] : []),
            ].join(" · ")}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {m && <State move={m} />}
          {m ? (
            <Link
              to="/console/moves/$moveId"
              params={{ moveId: m.id }}
              aria-label={`${showIt} for ${a.name}`}
              className="font-medium underline underline-offset-4"
            >
              {showIt}
            </Link>
          ) : (
            <Button
              size="sm"
              busy={busy === "look"}
              onClick={look}
              aria-label={`Look into it: ${a.name}`}
            >
              Look into it
            </Button>
          )}
          {m?.state !== MoveState.MOVING && (
            <Dialog
              title={`Delete ${a.name}?`}
              description="The archive goes from the server for good. A project that came from it stays."
              open={deleting}
              onOpenChange={setDeleting}
              trigger={
                <Button size="sm" aria-label={`Delete ${a.name}`}>
                  Delete
                </Button>
              }
              footer={
                <>
                  <DialogClose asChild>
                    <Button>Keep it</Button>
                  </DialogClose>
                  <Button
                    variant="danger"
                    busy={busy === "delete"}
                    onClick={async () => {
                      await run("delete", () =>
                        client.deleteArchive({ nodeId: node, archive: a.name }),
                      );
                      setDeleting(false);
                    }}
                  >
                    Delete it
                  </Button>
                </>
              }
            />
          )}
        </div>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}
