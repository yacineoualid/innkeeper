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
import {
  Button,
  lampButton,
  Notice,
  needButton,
  OnLamp,
  Rule,
  Rules,
  Skeleton,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  openingCommands,
  portKey,
  portLabel,
  portsOf,
  timeLeft,
  withPorts,
} from "../../lib/firewall.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useStepUp } from "../StepUp.tsx";
import { AddPort } from "./AddPort.tsx";
import { PrivateNetworks } from "./PrivateNetworks.tsx";
import { TurnOn } from "./TurnOn.tsx";

/** What can be reached on a server from outside, and who reaches it (ADR-0029, decisions 9 to 11). */
export function WhoGetsIn({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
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
  const [window, setWindow] = useState<"on" | "port">();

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

  if (isPending) return <Skeleton className="h-64" />;
  if (!data) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const settings = data.settings;
  const own = settings?.ports ?? [];
  const isOn = data.state === FirewallState.ON;
  const mayChange = canManage && !data.trial && data.state !== FirewallState.OTHER;
  const close = () => {
    setWindow(undefined);
    setProblem(undefined);
  };
  return (
    <>
      {data.trial && (
        <Trial
          until={data.trialUntil ? timestampMs(data.trialUntil) : 0}
          canManage={canManage}
          busy={busy}
          onKeep={() => run("keep", () => client.keepFirewall({ nodeId }))}
          onUndo={() => run("undo", () => client.undoFirewall({ nodeId }))}
        />
      )}
      {problem && !window && <Notice tone="danger">{problem}</Notice>}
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
        onAdd={mayChange && isOn ? () => setWindow("port") : undefined}
        busy={busy}
      />
      <Rules label="What guards it">
        <Rule
          name="The firewall"
          holds={holds(data)}
          action={
            mayChange &&
            (isOn ? (
              <Button
                busy={busy === "off"}
                onClick={() => void set("off", withPorts(settings, false, own))}
              >
                Turn the firewall off
              </Button>
            ) : (
              <Button
                disabled={data.state === FirewallState.APPLYING}
                onClick={() => setWindow("on")}
              >
                Turn the firewall on…
              </Button>
            ))
          }
        >
          <Meaning data={data} />
        </Rule>
        <PrivateNetworks nodeId={nodeId} canManage={canManage} />
      </Rules>
      {window === "on" && (
        <TurnOn
          nodeId={nodeId}
          own={own}
          busy={busy === "on"}
          problem={problem}
          onClose={close}
          onTurnOn={async (ports) => {
            if (await set("on", withPorts(settings, true, ports))) close();
          }}
        />
      )}
      {window === "port" && (
        <AddPort
          busy={busy === "add"}
          problem={problem}
          onClose={close}
          onAdd={async (p) => {
            if (await set("add", withPorts(settings, true, [...own, p]))) close();
          }}
        />
      )}
    </>
  );
}

function holds(data: GetFirewallResponse): string {
  switch (data.state) {
    case FirewallState.ON:
      return "It is on";
    case FirewallState.APPLYING:
      return "The server gets ready";
    case FirewallState.OTHER:
      return `This server has ${data.other}`;
    case FirewallState.FAILED:
      return "It could not be set up";
    default:
      return "It is off";
  }
}

function Meaning({ data }: { data: GetFirewallResponse }) {
  switch (data.state) {
    case FirewallState.ON:
      return "All but the ports above is closed. What the server itself begins is not limited.";
    case FirewallState.OFF:
      return "Every program on this server that listens can be reached from outside.";
    case FirewallState.UNDECIDED:
      return "Innkeeper did not turn it on by itself, because programs that it would close can be reached from outside. Turn it on here, and choose which of them stay open.";
    case FirewallState.OFF_THERE:
      return (
        <>
          Somebody turned it off on the server itself, with{" "}
          <code className="font-mono">innkeeperd firewall off</code>. Every program that listens can
          be reached from outside.
        </>
      );
    case FirewallState.FAILED:
      return <Notice tone="danger">{data.message}.</Notice>;
    case FirewallState.OTHER:
      return (
        <div className="flex flex-col gap-3">
          <p>So Innkeeper leaves the firewall to it, and changes nothing.</p>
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

/** Other settings are tried, for two minutes: somebody has to say that they still get in. */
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
    <OnLamp title="Do you still get in?">
      <div className="text-sm">
        <p>
          The server tries other settings. Open <strong>a new connection</strong>, such as this
          panel in a private window, and SSH. Then keep them. Otherwise the server goes back to
          those from before by itself.
        </p>
        <p
          role="timer"
          aria-label="Time left"
          className="mt-2 text-base font-semibold tabular-nums"
        >
          {timeLeft(until - now)} left
        </p>
      </div>
      {canManage && (
        <div className="flex flex-wrap gap-2.5">
          <button
            type="button"
            className={needButton}
            aria-busy={busy === "keep"}
            disabled={busy !== ""}
            onClick={onKeep}
          >
            Keep these settings
          </button>
          <button
            type="button"
            className={lampButton}
            aria-busy={busy === "undo"}
            disabled={busy !== ""}
            onClick={onUndo}
          >
            Go back now
          </button>
        </div>
      )}
    </OnLamp>
  );
}

/** What is open, what for, and for whom. What belongs together is one line. */
function PortTable({
  data,
  onRemove,
  onAdd,
  busy,
}: {
  data: GetFirewallResponse;
  onRemove?: (p: OwnPort) => void;
  onAdd?: () => void;
  busy: string;
}) {
  const own = (data.trial ?? data.settings)?.ports ?? [];
  const on = data.state === FirewallState.ON || data.trial?.on;
  const closes = onRemove && own.length > 0;
  return (
    <div className="rounded-xl border border-line bg-surface px-4 pb-4 text-sm sm:px-5">
      <div className="relative overflow-x-auto">
        <table className="w-full">
          <caption className="sr-only">
            {on ? "Open ports" : "Ports that it would leave open"}
          </caption>
          <thead className="text-fg-muted">
            <tr>
              <th scope="col" className="py-2.5 pe-4 text-start font-medium">
                {on ? "What is open" : "What would stay open"}
              </th>
              <th scope="col" className="py-2.5 pe-4 text-start font-medium">
                Port
              </th>
              <th scope="col" className="py-2.5 pe-4 text-start font-medium">
                Who reaches it
              </th>
              {closes && (
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody className="divide-y divide-line border-t border-line">
            {portsOf(data.rules).map((r) => (
              <tr key={r.purpose}>
                <th scope="row" className="py-2.5 pe-4 text-start font-normal">
                  <span className="font-medium">{r.name}</span>{" "}
                  {r.more && <span className="block text-fg-muted">{r.more}</span>}
                </th>
                <td className="py-2.5 pe-4 tabular-nums">{r.ports}</td>
                <td className="py-2.5 pe-4">Everyone</td>
                {closes && <td />}
              </tr>
            ))}
            {own.map((p) => (
              <tr key={portKey(p)}>
                <th
                  scope="row"
                  className="py-2.5 pe-4 text-start font-normal [overflow-wrap:anywhere]"
                >
                  <span className="font-medium">{p.note || "Opened here"}</span>{" "}
                  <span className="block text-fg-muted">Opened here</span>
                </th>
                <td className="py-2.5 pe-4 whitespace-nowrap tabular-nums">{portLabel(p)}</td>
                <td className="py-2.5 pe-4 break-all">{p.from.join(", ") || "Everyone"}</td>
                {closes && (
                  <td className="py-1.5 text-end">
                    <Button
                      size="sm"
                      busy={busy === portKey(p)}
                      aria-label={`Close ${portLabel(p)}`}
                      onClick={() => onRemove?.(p)}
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
      {(onAdd || on) && (
        <div className="flex flex-wrap items-center justify-between gap-3 pt-3">
          {onAdd ? (
            <Button onClick={onAdd}>
              <Plus aria-hidden size={16} />
              Open another port…
            </Button>
          ) : (
            <span />
          )}
          {on && <span className="text-fg-muted">All else is closed.</span>}
        </div>
      )}
    </div>
  );
}
