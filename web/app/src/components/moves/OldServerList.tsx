// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { NodeRole, NodeService, type OldServer, OldServerService } from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogClose,
  EmptyState,
  Field,
  Notice,
  SelectField,
} from "@innkeeper/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { Plus, Server } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { countWords, describeOldServer } from "../../lib/oldServers.ts";
import { useAction } from "../domains/useAction.ts";

/** The running servers whose accounts come here (ADR-0063). */
export function OldServerList() {
  const { data, error, isPending, refetch } = useQuery(
    OldServerService.method.listOldServers,
    {},
    { refetchInterval: 30_000 },
  );
  return (
    <Card
      title="Old servers"
      description="Connect a server with cPanel that still runs, and bring its accounts from there. The connection is made once, for all of them."
      actions={<Connect onChange={refetch} />}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data?.servers.length === 0 && (
        <EmptyState icon={<Server size={28} />} title="No old server yet">
          Nothing changes on it: Innkeeper only reads there.
        </EmptyState>
      )}
      {data && data.servers.length > 0 && (
        <ul aria-label="Old servers" className="divide-y divide-line">
          {data.servers.map((s) => (
            <Row key={s.id} server={s} />
          ))}
        </ul>
      )}
    </Card>
  );
}

function Row({ server: s }: { server: OldServer }) {
  const { label, tone } = describeOldServer(s);
  return (
    <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1 py-3">
      <div className="min-w-0">
        <Link
          to="/console/moves/from/$serverId"
          params={{ serverId: s.id }}
          className="font-medium break-all underline-offset-4 hover:underline"
        >
          {s.host}
        </Link>
        <p className="text-xs break-words text-fg-muted">
          {[s.panel, s.accounts > 0 ? countWords(s) : "", `to ${s.nodeName}`]
            .filter(Boolean)
            .join(" · ")}
        </p>
      </div>
      <Badge tone={tone}>{label}</Badge>
    </li>
  );
}

function Connect({ onChange }: { onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const navigate = useNavigate();
  const { data } = useQuery(NodeService.method.listNodes);
  const nodes = (data?.nodes ?? []).filter((n) => n.roles.includes(NodeRole.WEB));
  const { busy, error, run } = useAction(onChange);
  const [asking, setAsking] = useState(false);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("22");
  const [node, setNode] = useState("");
  const nodeId = node || nodes[0]?.id || "";
  const form = "connect-old-server";
  return (
    <Dialog
      title="Connect an old server"
      description="It has to run cPanel, and to let the root user in over SSH with a key. Which key that is comes next."
      open={asking}
      onOpenChange={setAsking}
      trigger={
        <Button size="sm">
          <Plus aria-hidden size={14} />
          Connect
        </Button>
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Not now</Button>
          </DialogClose>
          <Button
            type="submit"
            form={form}
            variant="primary"
            busy={busy === "connect"}
            disabled={host.trim() === "" || nodeId === ""}
          >
            Connect it
          </Button>
        </>
      }
    >
      <form
        id={form}
        className="flex flex-col gap-4"
        onSubmit={async (e) => {
          e.preventDefault();
          let id = "";
          await run(
            "connect",
            async () => {
              const res = await client.connectOldServer({
                nodeId,
                host: host.trim(),
                port: Number(port) || 0,
              });
              id = res.server?.id ?? "";
            },
            () => navigate({ to: "/console/moves/from/$serverId", params: { serverId: id } }),
          );
        }}
      >
        <Field
          label="Its name or address"
          value={host}
          onChange={(e) => setHost(e.target.value)}
          placeholder="server1.example.com"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          required
        />
        <Field
          label="Port of SSH"
          value={port}
          onChange={(e) => setPort(e.target.value)}
          inputMode="numeric"
          autoComplete="off"
          className="max-w-32"
        />
        {nodes.length > 1 && (
          <SelectField
            label="Its accounts come to"
            value={nodeId}
            onChange={(e) => setNode(e.target.value)}
          >
            {nodes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name}
              </option>
            ))}
          </SelectField>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
