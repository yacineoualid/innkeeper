// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BesideService,
  DeskService,
  type ReadTicketResponse,
  TeamService,
  type Ticket,
  TicketState,
  type TicketTopic,
} from "@innkeeper/api";
import { Aside, Button, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useSide } from "../../lib/side.tsx";
import { topicLabels, topics } from "../../lib/support.ts";
import { useAction } from "../domains/useAction.ts";
import { useStepUp } from "../StepUp.tsx";
import { useListAgain } from "./again.ts";
import { useBeside } from "./Beside.tsx";
import { Writers } from "./ByEmail.tsx";

/** Who looks after a ticket, what it is about, and its end. */
export function ThisTicket({
  data,
  ticket: t,
  myId,
  open,
  onClose,
  onDone,
}: {
  data: ReadTicketResponse;
  ticket: Ticket;
  myId: string | undefined;
  open: boolean;
  onClose: () => void;
  onDone: () => Promise<unknown>;
}) {
  const desk = createClient(DeskService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const navigate = useNavigate();
  const { staff } = useSide();
  const members = useQuery(TeamService.method.listMembers, {}, { enabled: staff }).data?.members;
  const takers = staff
    ? (members ?? [])
        .filter((m) => m.role !== "auditor")
        .map((m) => ({ userId: m.user?.id ?? "", name: m.user?.name ?? "" }))
    : data.takers;
  const listAgain = useListAgain();
  const [asked, setAsked] = useState<"delete" | "join">();
  const others = useBeside(t.id).data?.others ?? [];
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();

  async function run(what: string, action: () => Promise<unknown>, after = onDone) {
    if (busy) return;
    setBusy(what);
    setError(undefined);
    try {
      await stepUp(action);
      await queries.invalidateQueries({ refetchType: "none" });
      await after();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  const closed = t.state === TicketState.CLOSED;
  return (
    <Aside
      title="This ticket"
      description={`${t.number}: ${t.subject}`}
      open={open}
      onClose={onClose}
    >
      <SelectField
        label="Who looks after it"
        disabled={busy !== ""}
        value={t.takenById}
        onChange={(e) =>
          void run("take", () => desk.takeTicket({ id: t.id, userId: e.target.value }))
        }
      >
        <option value="">Nobody</option>
        {t.takenById && !takers.some((p) => p.userId === t.takenById) && (
          <option value={t.takenById}>{t.takenBy}</option>
        )}
        {takers.map((p) => (
          <option key={p.userId} value={p.userId}>
            {p.userId === myId ? `${p.name} (you)` : p.name}
          </option>
        ))}
      </SelectField>
      <SelectField
        label="About"
        disabled={busy !== ""}
        value={t.topic}
        onChange={(e) =>
          void run("topic", () =>
            desk.changeTicket({
              id: t.id,
              topic: Number(e.target.value) as TicketTopic,
              onTop: t.onTop,
            }),
          )
        }
      >
        {topics.map((x) => (
          <option key={x} value={x}>
            {topicLabels[x]}
          </option>
        ))}
      </SelectField>
      <div className="flex flex-wrap gap-2.5">
        <Button
          busy={busy === "top"}
          onClick={() =>
            void run("top", () => desk.changeTicket({ id: t.id, topic: t.topic, onTop: !t.onTop }))
          }
        >
          {t.onTop ? "Not on top any more" : "Put it on top"}
        </Button>
        <Button
          busy={busy === "close"}
          onClick={() => void run("close", () => desk.closeTicket({ id: t.id, closed: !closed }))}
        >
          {closed ? "Open it again" : "Close it without a word"}
        </Button>
        {!asked && others.length > 0 && (
          <Button onClick={() => setAsked("join")}>Put it into another one…</Button>
        )}
      </div>
      {asked === "join" && (
        <Join ticket={t} others={others} onCancel={() => setAsked(undefined)} onDone={onDone} />
      )}
      {data.emails && <Writers data={data} onChange={onDone} />}
      {!asked && (
        <div>
          <Button onClick={() => setAsked("delete")}>Delete it…</Button>
        </div>
      )}
      {asked === "delete" && (
        <Notice tone="warning" title="Delete this ticket?">
          <p>
            It is gone at once, for you and for whoever asked. The audit log keeps its number, and
            nothing that was written.
          </p>
          <div className="mt-3 flex flex-wrap gap-3">
            <Button
              variant="danger"
              busy={busy === "delete"}
              onClick={() =>
                void run(
                  "delete",
                  () => desk.deleteTicket({ id: t.id }),
                  async () => {
                    // The next one is opened from the list, which must not have this one any more.
                    await listAgain();
                    await navigate({ to: "/console/support", replace: true });
                  },
                )
              }
            >
              Delete the ticket
            </Button>
            <Button onClick={() => setAsked(undefined)}>Keep it</Button>
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </Aside>
  );
}

/** Puts all of a ticket into another one of the same people. */
function Join({
  ticket: t,
  others,
  onDone,
  onCancel,
}: {
  ticket: Ticket;
  others: Ticket[];
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(BesideService, useTransport());
  const navigate = useNavigate();
  const listAgain = useListAgain();
  const [into, setInto] = useState("");
  const { busy, error, run } = useAction(onDone);
  return (
    <form
      aria-label="Put it into another one"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (!into) return;
        void run(
          "join",
          () => client.joinTickets({ fromId: t.id, intoId: into }),
          async () => {
            await listAgain();
            await navigate({
              to: "/console/support/$ticketId",
              params: { ticketId: into },
              replace: true,
            });
          },
        );
      }}
      className="flex flex-col gap-3 rounded-lg border border-line bg-canvas p-4"
    >
      <p className="text-sm">
        All that was written here goes into the other ticket, in the order in which it was written.
        This number and all links lead there. Whoever takes part in one of them reads both. That
        cannot be undone.
      </p>
      <SelectField label="Into" value={into} onChange={(e) => setInto(e.target.value)}>
        <option value="" disabled>
          Choose…
        </option>
        {others.map((o) => (
          <option key={o.id} value={o.id}>
            {o.number}: {o.subject}
          </option>
        ))}
      </SelectField>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" busy={busy !== ""} disabled={!into}>
          Join them
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
