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
import { Badge, Button, Card, Checkbox, Notice } from "@innkeeper/ui";
import { Webhook } from "lucide-react";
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
    <Card title="Webhooks">
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          We call the address as soon as something happens. We send what happened and IDs, and
          nothing of people: the program asks for the rest, with its key.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {made && <NewSecret made={made} onDone={() => setMade(undefined)} />}
        {data && data.hooks.length === 0 && !making && (
          <p className="text-fg-muted">There is none yet.</p>
        )}
        {data && data.hooks.length > 0 && (
          <ul aria-label="Webhooks" className="divide-y divide-line rounded-md border border-line">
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
        {data &&
          (making ? (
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
          ) : (
            <div>
              <Button
                disabled={data.hooks.length >= data.most}
                onClick={() => {
                  setMade(undefined);
                  setMaking(true);
                }}
              >
                <Webhook aria-hidden size={14} />
                Make a webhook…
              </Button>
            </div>
          ))}
      </div>
    </Card>
  );
}

function NewSecret({ made, onDone }: { made: Made; onDone: () => void }) {
  return (
    <Notice tone="success">
      <div className="flex flex-col gap-3">
        <p>
          This is the secret of <strong>{made.hook}</strong>. With it, the program can tell that it
          was us who called. Copy it now: <strong>we do not show it again</strong>.
        </p>
        <CopyField label="Secret" value={made.secret} />
        <div>
          <Button onClick={onDone}>I have it</Button>
        </div>
      </div>
    </Notice>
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
  const [open, setOpen] = useState<"change" | "secret" | "remove" | "sent">();
  const [tried, setTried] = useState<Delivery>();
  const stopped = h.stop !== HookStop.UNSPECIFIED;
  const is = howItIs(h);
  if (open === "change")
    return (
      <li className="p-3">
        <HookForm
          types={types}
          hook={h}
          mayBeInside={mayBeInside}
          busy={busy !== ""}
          error={error}
          onCancel={() => setOpen(undefined)}
          onSave={(w) =>
            void run("change", () => hooks.changeHook({ id: h.id, ...w })).then(
              (ok) => ok && setOpen(undefined),
            )
          }
        />
      </li>
    );
  return (
    <li className="flex flex-col gap-3 p-3">
      <div className="flex flex-col gap-1">
        <p className="flex flex-wrap items-center gap-2 font-medium break-words">
          {h.name}
          <Badge tone={is.tone}>{is.text}</Badge>
        </p>
        <p className="font-mono text-xs break-all">{h.url}</p>
        <p className="text-xs text-fg-muted">
          {h.types.length > 0 ? `Hears of ${h.types.join(", ")}` : "Hears of everything"}
          {h.inside && " · May be in a private network"}
          {h.workedAt && ` · Took something last on ${formatTime(h.workedAt)}`}
          {h.waiting > 0 && ` · ${h.waiting} on their way`}
          {h.failed > 0 && ` · ${h.failed} did not arrive`}
        </p>
      </div>
      {h.oldSecretUntil && (
        <p className="text-xs text-fg-muted">
          The secret of before is good until {formatTime(h.oldSecretUntil)}, too.
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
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
        <Button
          size="sm"
          aria-expanded={open === "sent"}
          aria-label={`What was sent: ${h.name}`}
          onClick={() => setOpen(open === "sent" ? undefined : "sent")}
        >
          What was sent
        </Button>
        <Button size="sm" aria-label={`Change…: ${h.name}`} onClick={() => setOpen("change")}>
          Change…
        </Button>
        <Button size="sm" aria-label={`New secret…: ${h.name}`} onClick={() => setOpen("secret")}>
          New secret…
        </Button>
        <Button
          size="sm"
          busy={busy === "stop"}
          disabled={busy !== ""}
          aria-label={`${stopped ? "Let it go on" : "Stop it"}: ${h.name}`}
          onClick={() =>
            void run("stop", () =>
              stopped ? hooks.letHookGoOn({ id: h.id }) : hooks.stopHook({ id: h.id }),
            )
          }
        >
          {stopped ? "Let it go on" : "Stop it"}
        </Button>
        <Button size="sm" aria-label={`Remove…: ${h.name}`} onClick={() => setOpen("remove")}>
          Remove…
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {tried && (
        <Notice tone={tried.state === DeliveryState.DONE ? "success" : "warning"}>
          {tried.state === DeliveryState.DONE
            ? `It arrived. The answer was ${tried.status}, after ${tried.tookMs} ms.`
            : `It did not arrive. ${tried.problem}`}
        </Notice>
      )}
      {open === "secret" && (
        <Notice tone="info">
          <div className="flex flex-col gap-3">
            <p>
              For a day, we sign with both, so that you can change it in the program without a gap.
              After that, the secret of now is good for nothing.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                busy={busy === "secret"}
                disabled={busy !== ""}
                onClick={() =>
                  void run("secret", async () => {
                    const res = await hooks.newHookSecret({ id: h.id });
                    onMade({ hook: h.name, secret: res.secret });
                  }).then((ok) => ok && setOpen(undefined))
                }
              >
                Make a new secret
              </Button>
              <Button onClick={() => setOpen(undefined)}>Cancel</Button>
            </div>
          </div>
        </Notice>
      )}
      {open === "remove" && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>Nothing is sent there any more, and the list of what was sent goes with it.</p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy === "remove"}
                onClick={() => void run("remove", () => hooks.removeHook({ id: h.id }))}
              >
                Remove {h.name}
              </Button>
              <Button onClick={() => setOpen(undefined)}>Keep it</Button>
            </div>
          </div>
        </Notice>
      )}
      {open === "sent" && <Sent hook={h} />}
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
