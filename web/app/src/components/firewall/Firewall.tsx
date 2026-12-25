// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  FirewallService,
  type FirewallSettings,
  FirewallState,
  type GetFirewallResponse,
  type OwnPort,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  describeFirewall,
  openingCommands,
  portKey,
  portLabel,
  purposeName,
  timeLeft,
  withPorts,
} from "../../lib/firewall.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useStepUp } from "../StepUp.tsx";
import { AddPort } from "./AddPort.tsx";
import { TurnOn } from "./TurnOn.tsx";

/** What can be reached on a server from outside (ADR-0029, decisions 9 to 11). */
export function FirewallCard({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  const { data, error, isPending } = useQuery(
    FirewallService.method.getFirewall,
    { nodeId },
    {
      refetchInterval: (query) =>
        query.state.data?.trial || query.state.data?.state === FirewallState.APPLYING
          ? 2_000
          : 30_000,
      // FirewallSettings may have closed this very connection.
      retry: false,
    },
  );
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();
  const [turningOn, setTurningOn] = useState(false);

  /** Runs a call, and shows what is wrong with it. It reports whether it went well. */
  async function run(what: string, call: () => Promise<unknown>): Promise<boolean> {
    setBusy(what);
    setProblem(undefined);
    try {
      await call();
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
      return false;
    } finally {
      setBusy("");
      await queryClient.invalidateQueries();
    }
  }
  const client = createClient(FirewallService, transport);
  const set = (what: string, settings: FirewallSettings) =>
    run(what, () => stepUp(() => client.setFirewall({ nodeId, settings })));

  if (isPending) {
    return (
      <Card title="Firewall">
        <p className="text-fg-muted">Loading…</p>
      </Card>
    );
  }
  if (!data) {
    return (
      <Card title="Firewall">
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Card>
    );
  }
  const { label, tone } = describeFirewall(data.state);
  const settings = data.settings;
  const own = settings?.ports ?? [];
  const isOn = data.state === FirewallState.ON;
  const mayChange = canManage && !data.trial && data.state !== FirewallState.OTHER;
  return (
    <Card
      title="Firewall"
      description="What can be reached on this server from outside. What the server itself begins is not limited."
      actions={<Badge tone={tone}>{label}</Badge>}
    >
      <div className="flex flex-col gap-4">
        <Explanation data={data} />
        {data.trial && (
          <Trial
            until={data.trialUntil ? timestampMs(data.trialUntil) : 0}
            canManage={canManage}
            busy={busy}
            onKeep={() => run("keep", () => client.keepFirewall({ nodeId }))}
            onUndo={() => run("undo", () => client.undoFirewall({ nodeId }))}
          />
        )}
        <PortTable
          data={data}
          onRemove={
            mayChange
              ? (p) =>
                  set(
                    portKey(p),
                    withPorts(
                      settings,
                      isOn,
                      own.filter((o) => o !== p),
                    ),
                  )
              : undefined
          }
          busy={busy}
        />
        {problem && <Notice tone="danger">{problem}</Notice>}
        {mayChange && isOn && (
          <AddPort
            busy={busy === "add"}
            onAdd={(p) => set("add", withPorts(settings, true, [...own, p]))}
          />
        )}
        {mayChange && (
          <div>
            {isOn ? (
              <Button
                variant="secondary"
                busy={busy === "off"}
                onClick={() => void set("off", withPorts(settings, false, own))}
              >
                Turn the firewall off
              </Button>
            ) : (
              <Button
                variant="primary"
                disabled={data.state === FirewallState.APPLYING}
                onClick={() => setTurningOn(true)}
              >
                Turn the firewall on
              </Button>
            )}
          </div>
        )}
      </div>
      {turningOn && (
        <TurnOn
          nodeId={nodeId}
          own={own}
          busy={busy === "on"}
          problem={problem}
          onClose={() => setTurningOn(false)}
          onTurnOn={async (ports) => {
            if (await set("on", withPorts(settings, true, ports))) setTurningOn(false);
          }}
        />
      )}
    </Card>
  );
}

function Explanation({ data }: { data: GetFirewallResponse }) {
  switch (data.state) {
    case FirewallState.OFF:
      return (
        <Notice tone="warning">
          Every program on this server that listens can be reached from outside.
        </Notice>
      );
    case FirewallState.UNDECIDED:
      return (
        <Notice tone="warning">
          Innkeeper did not turn the firewall on by itself, because programs that it would close can
          be reached from outside. Turn it on here, and choose which of them stay open.
        </Notice>
      );
    case FirewallState.OFF_THERE:
      return (
        <Notice tone="warning">
          Somebody turned the firewall off on the server itself, with{" "}
          <code className="font-mono">innkeeperd firewall off</code>.
        </Notice>
      );
    case FirewallState.FAILED:
      return <Notice tone="danger">The firewall could not be set up: {data.message}.</Notice>;
    case FirewallState.OTHER:
      return (
        <div className="flex flex-col gap-3">
          <p>
            This server has <strong>{data.other}</strong>, so Innkeeper leaves the firewall to it
            and changes nothing.
          </p>
          {data.otherClosed.length > 0 && (
            <Notice tone="warning">
              <p>
                It does not open {data.otherClosed.map(portLabel).join("; ")}. Open what you need on
                the server:
              </p>
              <CopyField label="Command" value={openingCommands(data.other, data.otherClosed)} />
            </Notice>
          )}
        </div>
      );
  }
  return null;
}

/** Says that settings are being tried, and lets somebody keep them. */
function Trial({
  until,
  canManage,
  busy,
  onKeep,
  onUndo,
}: {
  until: number;
  canManage: boolean;
  busy: string;
  onKeep: () => void;
  onUndo: () => void;
}) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, []);
  return (
    <Notice tone="warning" title="The server is trying other settings">
      <p>
        Make sure that you still get in: open <strong>a new connection</strong>, such as this panel
        in a private window, and SSH. Then keep the settings. Otherwise the server goes back to
        those from before by itself.
      </p>
      <p role="timer" aria-label="Time left" className="mt-1 font-medium tabular-nums">
        {timeLeft(until - now)} left
      </p>
      {canManage && (
        <div className="mt-2 flex flex-wrap gap-2">
          <Button variant="primary" busy={busy === "keep"} disabled={busy !== ""} onClick={onKeep}>
            Keep these settings
          </Button>
          <Button busy={busy === "undo"} disabled={busy !== ""} onClick={onUndo}>
            Go back now
          </Button>
        </div>
      )}
    </Notice>
  );
}

function PortTable({
  data,
  onRemove,
  busy,
}: {
  data: GetFirewallResponse;
  onRemove?: (p: OwnPort) => void;
  busy: string;
}) {
  const own = (data.trial ?? data.settings)?.ports ?? [];
  const on = data.state === FirewallState.ON || data.trial?.on;
  return (
    <div className="relative overflow-x-auto">
      <table className="w-full text-sm">
        <caption className="pb-2 text-start font-medium">
          {on ? "Open ports" : "Ports that it would leave open"}
        </caption>
        <thead className="text-fg-muted">
          <tr>
            <th scope="col" className="py-1.5 pe-3 text-start font-medium">
              Port
            </th>
            <th scope="col" className="px-3 py-1.5 text-start font-medium">
              For
            </th>
            <th scope="col" className="px-3 py-1.5 text-start font-medium">
              From
            </th>
            {onRemove && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {data.rules.map((r) => (
            <tr key={`${r.purpose} ${portKey(r)}`} className="border-line border-t">
              <td className="py-1.5 pe-3 whitespace-nowrap tabular-nums">{portLabel(r)}</td>
              <td className="px-3 py-1.5">{purposeName(r.purpose)}</td>
              <td className="px-3 py-1.5">Everyone</td>
              {onRemove && <td />}
            </tr>
          ))}
          {own.map((p) => (
            <tr key={portKey(p)} className="border-line border-t">
              <td className="py-1.5 pe-3 whitespace-nowrap tabular-nums">{portLabel(p)}</td>
              <td className="px-3 py-1.5 break-words">{p.note || "Opened here"}</td>
              <td className="px-3 py-1.5 break-all">{p.from.join(", ") || "Everyone"}</td>
              {onRemove && (
                <td className="py-1 text-end">
                  <Button
                    size="sm"
                    busy={busy === portKey(p)}
                    aria-label={`Close ${portLabel(p)}`}
                    onClick={() => onRemove(p)}
                  >
                    Close
                  </Button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
