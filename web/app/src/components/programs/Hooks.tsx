// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Delivery,
  DeliveryState,
  type EventType,
  type Hook,
  HookService,
  HookStop,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Checkbox,
  Dialog,
  Menu,
  MenuItem,
  Notice,
  PageHead,
  Skeleton,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ChevronDown, Webhook } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { howItIs } from "../../lib/hooks.ts";
import { useAction } from "../domains/useAction.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { HookForm } from "./HookForm.tsx";

/** A secret that was made just now. It is shown once. */
interface Made {
  hook: string;
  secret: string;
}

/** Addresses that are told what happened (ADR-0057), by the host or for a reseller (ADR-0069). */
export function Hooks({ resellerId = "" }: { resellerId?: string }) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    HookService.method.listHooks,
    { resellerId },
    { refetchInterval: 15_000 },
  );
  const { busy, error: failed, run } = useAction(refetch);
  const [making, setMaking] = useState(false);
  const [made, setMade] = useState<Made>();
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Webhooks"
        back={<Link to="/console/programs">Programs</Link>}
        actions={
          data && (
            <Button
              variant="primary"
              size="md"
              disabled={data.hooks.length >= data.most}
              onClick={() => setMaking(true)}
            >
              <Webhook aria-hidden size={16} />
              Make a webhook…
            </Button>
          )
        }
      >
        We call the address of a program as soon as something happens, such as a new customer or a
        bill that is paid. We send what happened and IDs, and nothing of people: the program asks
        for the rest, with its key. It can also ask for the last 30 days, at the path /events.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <Skeleton className="h-20" />}
      {data && data.hooks.length === 0 && <p className="text-fg-muted">There is none yet.</p>}
      {data && data.hooks.length > 0 && (
        <ul
          aria-label="Webhooks"
          className="divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm sm:px-5"
        >
          {data.hooks.map((h) => (
            <Item
              key={h.id}
              hook={h}
              types={data.types}
              mayBeInside={resellerId === ""}
              onChange={refetch}
              onMade={setMade}
            />
          ))}
        </ul>
      )}
      {data && (
        <Dialog open={making} onOpenChange={setMaking} keep title="Make a webhook">
          <HookForm
            types={data.types}
            mayBeInside={resellerId === ""}
            busy={busy !== ""}
            error={failed}
            onCancel={() => setMaking(false)}
            onSave={(w) =>
              void run("make", async () => {
                const res = await createClient(HookService, transport).createHook({
                  ...w,
                  resellerId,
                });
                setMade({ hook: res.hook?.name ?? w.name, secret: res.secret });
              }).then((ok) => ok && setMaking(false))
            }
          />
        </Dialog>
      )}
      <Dialog
        open={!!made}
        onOpenChange={(now) => !now && setMade(undefined)}
        keep
        title={`The secret of ${made?.hook}`}
        footer={
          <Button variant="primary" onClick={() => setMade(undefined)}>
            I have it
          </Button>
        }
      >
        {made && (
          <div className="flex flex-col gap-3 text-sm">
            <p>
              With it, the program can tell that it was us who called. Copy it now:{" "}
              <strong>we do not show it again</strong>.
            </p>
            <CopyField label="Secret" value={made.secret} />
          </div>
        )}
      </Dialog>
    </div>
  );
}

function Item({
  hook: h,
  types,
  mayBeInside,
  onChange,
  onMade,
}: {
  hook: Hook;
  types: EventType[];
  mayBeInside: boolean;
  onChange: () => Promise<unknown>;
  onMade: (made: Made) => void;
}) {
  const hooks = createClient(HookService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [open, setOpen] = useState<"change" | "secret" | "remove">();
  const [sent, setSent] = useState(false);
  const [tried, setTried] = useState<Delivery>();
  const stopped = h.stop !== HookStop.UNSPECIFIED;
  const is = howItIs(h);
  const close = () => setOpen(undefined);
  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex min-w-0 flex-1 basis-64 flex-col gap-0.5">
          <p className="flex flex-wrap items-center gap-2 text-base font-medium break-words">
            <span>{h.name}</span>
            <Badge tone={is.tone}>{is.text}</Badge>
          </p>
          <p className="font-mono text-xs break-all">{h.url}</p>
          <p className="text-fg-muted">
            {h.types.length > 0 ? `Hears of ${h.types.join(", ")}` : "Hears of everything"}
            {h.inside && " · May be in a private network"}
            {h.workedAt && ` · Took something last on ${formatTime(h.workedAt)}`}
            {h.waiting > 0 && ` · ${h.waiting} on their way`}
            {h.failed > 0 && ` · ${h.failed} did not arrive`}
          </p>
          {h.oldSecretUntil && (
            <p className="text-fg-muted">
              The secret of before is good until {formatTime(h.oldSecretUntil)}, too.
            </p>
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            busy={busy === "try"}
            disabled={busy !== ""}
            aria-label={`Try it: ${h.name}`}
            onClick={() =>
              void run("try", async () => {
                setTried(undefined);
                setTried((await hooks.tryHook({ id: h.id })).delivery);
              })
            }
          >
            Try it
          </Button>
          <Button aria-label={`Change…: ${h.name}`} onClick={() => setOpen("change")}>
            Change…
          </Button>
          <Menu
            align="end"
            trigger={
              <Button busy={busy === "stop"} aria-label={`More for ${h.name}`}>
                More
                <ChevronDown aria-hidden size={14} />
              </Button>
            }
          >
            <MenuItem onSelect={() => setSent(!sent)}>
              {sent ? "Put away what was sent" : "What was sent"}
            </MenuItem>
            <MenuItem onSelect={() => setOpen("secret")}>New secret…</MenuItem>
            <MenuItem
              disabled={busy !== ""}
              onSelect={() =>
                void run("stop", () =>
                  stopped ? hooks.letHookGoOn({ id: h.id }) : hooks.stopHook({ id: h.id }),
                )
              }
            >
              {stopped ? "Let it go on" : "Stop it"}
            </MenuItem>
            <MenuItem danger onSelect={() => setOpen("remove")}>
              Remove…
            </MenuItem>
          </Menu>
        </div>
      </div>
      {error && !open && <Notice tone="danger">{error}</Notice>}
      {tried && (
        <Notice tone={tried.state === DeliveryState.DONE ? "success" : "warning"}>
          {tried.state === DeliveryState.DONE
            ? `It arrived. The answer was ${tried.status}, after ${tried.tookMs} ms.`
            : `It did not arrive. ${tried.problem}`}
        </Notice>
      )}
      {sent && <Sent hook={h} />}
      <Dialog open={open === "change"} onOpenChange={close} keep title={`Change ${h.name}`}>
        <HookForm
          types={types}
          hook={h}
          mayBeInside={mayBeInside}
          busy={busy !== ""}
          error={error}
          onCancel={close}
          onSave={(w) =>
            void run("change", () => hooks.changeHook({ id: h.id, ...w })).then(
              (ok) => ok && close(),
            )
          }
        />
      </Dialog>
      <Dialog
        open={open === "secret"}
        onOpenChange={close}
        title={`A new secret for ${h.name}`}
        description="For a day, we sign with both, so that you can change it in the program without a gap. After that, the secret of now is good for nothing."
        footer={
          <>
            <Button onClick={close}>Cancel</Button>
            <Button
              variant="primary"
              busy={busy === "secret"}
              disabled={busy !== ""}
              onClick={() =>
                void run("secret", async () => {
                  const res = await hooks.newHookSecret({ id: h.id });
                  onMade({ hook: h.name, secret: res.secret });
                }).then((ok) => ok && close())
              }
            >
              Make a new secret
            </Button>
          </>
        }
      >
        {error && <Notice tone="danger">{error}</Notice>}
      </Dialog>
      <Dialog
        open={open === "remove"}
        onOpenChange={close}
        title={`Remove ${h.name}`}
        description="Nothing is sent there any more, and the list of what was sent goes with it."
        footer={
          <>
            <Button onClick={close}>Keep it</Button>
            <Button
              variant="danger"
              busy={busy === "remove"}
              onClick={() => void run("remove", () => hooks.removeHook({ id: h.id }))}
            >
              Remove {h.name}
            </Button>
          </>
        }
      >
        {error && <Notice tone="danger">{error}</Notice>}
      </Dialog>
    </li>
  );
}

const states: Record<DeliveryState, { tone: "success" | "warning" | "danger"; text: string }> = {
  [DeliveryState.UNSPECIFIED]: { tone: "warning", text: "" },
  [DeliveryState.WAITS]: { tone: "warning", text: "Comes again" },
  [DeliveryState.DONE]: { tone: "success", text: "Arrived" },
  [DeliveryState.FAILED]: { tone: "danger", text: "Did not arrive" },
};

/** What was sent to an address in the last 30 days. */
function Sent({ hook }: { hook: Hook }) {
  const [onlyFailed, setOnlyFailed] = useState(false);
  const [page, setPage] = useState(0);
  const { data, error, refetch } = useQuery(
    HookService.method.listDeliveries,
    { hookId: hook.id, onlyFailed, page },
    { refetchInterval: 15_000 },
  );
  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-3">
      <Checkbox
        label="Only what did not arrive"
        checked={onlyFailed}
        onChange={(e) => {
          setOnlyFailed(e.target.checked);
          setPage(0);
        }}
      />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data?.deliveries.length === 0 && (
        <p className="text-sm text-fg-muted">There is nothing in the last 30 days.</p>
      )}
      {data && data.deliveries.length > 0 && (
        <ul aria-label={`Sent to ${hook.name}`} className="divide-y divide-line">
          {data.deliveries.map((d) => (
            <SentRow key={d.id} delivery={d} onChange={refetch} />
          ))}
        </ul>
      )}
      {(page > 0 || data?.more) && (
        <div className="flex gap-2">
          <Button size="sm" disabled={page === 0} onClick={() => setPage(page - 1)}>
            Newer
          </Button>
          <Button size="sm" disabled={!data?.more} onClick={() => setPage(page + 1)}>
            Older
          </Button>
        </div>
      )}
    </div>
  );
}

function SentRow({
  delivery: d,
  onChange,
}: {
  delivery: Delivery;
  onChange: () => Promise<unknown>;
}) {
  const hooks = createClient(HookService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const is = states[d.state];
  const type = d.event?.type === "trial" ? "A trial" : (d.event?.type ?? "");
  const when = formatTime(d.event?.timestamp);
  return (
    <li className="py-2">
      <details>
        <summary className="cursor-pointer rounded-md outline-none focus-visible:ring-2 focus-visible:ring-focus">
          <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
            <span className="font-mono text-xs">{type}</span>
            <span className="text-xs text-fg-muted">{when}</span>
            <Badge tone={is.tone}>{is.text}</Badge>
            {d.status > 0 && <span className="text-xs text-fg-muted">{d.status}</span>}
          </span>
        </summary>
        <div className="flex flex-col gap-3 pt-3 text-sm sm:ps-5">
          <p>
            {d.problem || "All is well."}{" "}
            <span className="text-fg-muted">
              {d.tries === 1 ? "Tried once" : `Tried ${d.tries} times`}
              {d.triedAt && `, last on ${formatTime(d.triedAt)}`}
              {d.nextAt && `. The next try is on ${formatTime(d.nextAt)} or later`}.
            </span>
          </p>
          <Text title="What was sent" text={d.body} />
          {d.answer && <Text title="What came back" text={d.answer} />}
          {error && <Notice tone="danger">{error}</Notice>}
          <div>
            <Button
              size="sm"
              busy={busy === "again"}
              disabled={busy !== ""}
              aria-label={`Send again: ${type}, ${when}`}
              onClick={() => void run("again", () => hooks.sendAgain({ id: d.id }))}
            >
              Send again
            </Button>
          </div>
        </div>
      </details>
    </li>
  );
}

function Text({ title, text }: { title: string; text: string }) {
  return (
    <div>
      <p className="mb-1 font-medium">{title}</p>
      <pre className="rounded-md bg-canvas p-3 text-xs break-all whitespace-pre-wrap">{text}</pre>
    </div>
  );
}
