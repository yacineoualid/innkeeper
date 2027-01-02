// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CreateJoinTokenResponse,
  type Node,
  NodeRole,
  NodeService,
  NodeStatus,
  SystemService,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Checkbox,
  ChoiceGroup,
  Dialog,
  LitDoor,
  Notice,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { addCommand, given, joinCommand, nodeRoles } from "../../lib/nodes.ts";
import { jobWords, type ServerFor, serversFor } from "../../lib/servers.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useStepUp } from "../StepUp.tsx";

/** Adds a server: what it is for, the command for it, and then it calls. */
export function AddServer({
  here,
  onClose,
  onCreated,
}: {
  /** Those that are here already. */
  here: Node[];
  onClose: () => void;
  onCreated: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const form = useId();
  const [what, setWhat] = useState<ServerFor>("sites");
  const [roles, setRoles] = useState<NodeRole[]>([NodeRole.WEB]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [made, setMade] = useState<CreateJoinTokenResponse>();
  // Whoever is new since then is the one that was awaited.
  const [before] = useState(() => new Set(here.map((n) => n.id)));
  const version = useQuery(SystemService.method.getVersion).data?.version ?? "";
  const nodes = useQuery(
    NodeService.method.listNodes,
    { includeRemoved: true },
    { enabled: !!made, refetchInterval: 3_000 },
  ).data?.nodes;
  const picked = what === "each" ? roles : serversFor[what];
  const arrived = made && nodes?.find((n) => !before.has(n.id));

  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    // The action can run twice (after a passkey confirmation), so it keeps the roles picked now.
    const now = [...picked];
    try {
      const client = createClient(NodeService, transport);
      setMade(await stepUp(() => client.createJoinToken({ roles: now })));
      onCreated();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title="Add a server"
      description="A new one with Ubuntu 24.04 or AlmaLinux 9, and nothing on it yet."
      footer={
        arrived ? (
          <>
            <Button onClick={onClose}>Close</Button>
            <Link
              to="/console/servers/$serverId"
              params={{ serverId: arrived.id }}
              className={buttonClasses({ variant: "primary" })}
            >
              Look at {arrived.name}
            </Link>
          </>
        ) : made ? (
          <Button onClick={onClose}>Close</Button>
        ) : (
          <>
            <Button onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button
              type="submit"
              form={form}
              variant="primary"
              busy={busy}
              disabled={picked.length === 0}
            >
              Show the command
            </Button>
          </>
        )
      }
    >
      {arrived ? (
        <div role="status" className="flex flex-col items-center gap-3 py-2 text-center">
          <LitDoor light={1} className="h-24" />
          <p className="text-lg font-semibold">{arrived.name} is there</p>
          <p className="text-sm text-fg-muted">
            {arrived.status === NodeStatus.WAITING
              ? "It has joined, and its agent is starting."
              : `${jobWords(arrived.roles)}. What that needs is being installed on it.`}
          </p>
        </div>
      ) : made ? (
        <Command token={made.token} version={version} />
      ) : (
        <form id={form} onSubmit={(e) => void create(e)} className="flex flex-col gap-4">
          <ChoiceGroup<ServerFor>
            legend="What is it for?"
            name="what-for"
            value={what}
            onChange={setWhat}
            choices={[
              {
                value: "sites",
                label: "Websites",
                hint: "With their databases, apps and mail. New projects can go there.",
              },
              {
                value: "names",
                label: "A second name server",
                hint: "So that your domains are found while the first one is away.",
              },
              {
                value: "each",
                label: "Choose each job…",
                hint: "For whoever knows what each of them does.",
              },
            ]}
          />
          {what === "each" && (
            <fieldset className="flex flex-col gap-2">
              <legend className="mb-2 text-sm font-medium">Its jobs</legend>
              <div className="grid gap-2 sm:grid-cols-2">
                {nodeRoles.map((r) => (
                  <Checkbox
                    key={r.role}
                    label={r.name}
                    hint={r.description}
                    checked={roles.includes(r.role)}
                    onChange={(e) =>
                      setRoles(
                        e.target.checked ? [...roles, r.role] : roles.filter((x) => x !== r.role),
                      )
                    }
                  />
                ))}
              </div>
              {roles.length === 0 && (
                <p className="text-sm text-fg-muted">Choose at least one of them.</p>
              )}
            </fieldset>
          )}
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      )}
    </Dialog>
  );
}

function Command({ token, version }: { token: string; version: string }) {
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <h3 className="text-sm font-semibold">Run this on it</h3>
        <CopyField label="Join command" value={addCommand(token, version)} />
        <p className="text-sm text-fg-muted">
          It works once, for an hour, and is shown only now. The new server has to reach this one on
          port 8444.
        </p>
      </div>
      {given(version) && (
        <details className="text-sm">
          <summary className="w-fit cursor-pointer rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
            If it has the agent already
          </summary>
          <div className="pt-2">
            <CopyField label="Command for the agent" value={joinCommand(token)} />
          </div>
        </details>
      )}
      <div role="status" className="flex items-center gap-3 border-t border-line pt-4">
        <LitDoor light={0} className="h-11" />
        <div className="text-sm">
          <p className="font-semibold">It has not called yet</p>
          <p className="text-fg-muted">
            You can close this. It stands in the list as soon as it is there.
          </p>
        </div>
      </div>
    </div>
  );
}
