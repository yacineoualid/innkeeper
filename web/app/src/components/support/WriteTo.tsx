// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { CustomerService, DeskService, HostingService, TicketTopic } from "@innkeeper/api";
import { Button, Dialog, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useSide } from "../../lib/side.tsx";
import { topicLabels, topics } from "../../lib/support.ts";
import { useListAgain } from "./again.ts";

/** Begins a ticket for a customer, such as after a call. */
export function WriteTo({
  to,
  onClose,
}: {
  to?: { customerId: string; projectId: string };
  onClose: () => void;
}) {
  const id = useId();
  const client = createClient(DeskService, useTransport());
  const queries = useQueryClient();
  const listAgain = useListAgain();
  const navigate = useNavigate();
  const { resellerId } = useSide();
  // To those of a reseller, the reseller writes.
  const customers = (
    useQuery(CustomerService.method.listCustomers, { resellerId }).data?.customers ?? []
  ).filter((c) => c.resellerId === "" || c.resellerId === resellerId);
  const accounts =
    useQuery(HostingService.method.listAccounts, { resellerId }).data?.accounts ?? [];
  const [customerId, setCustomerId] = useState(to?.customerId ?? "");
  const [projectId, setProjectId] = useState(to?.projectId ?? "");
  const [topic, setTopic] = useState(to ? TicketTopic.OTHER : TicketTopic.TROUBLE);
  const [subject, setSubject] = useState("");
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const projects = accounts.filter((a) => customerId && a.customerId === customerId);

  async function write(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!customerId) return setError("Choose a customer.");
    setBusy(true);
    setError(undefined);
    try {
      const { id } = await client.writeTicket({ customerId, projectId, topic, subject, text });
      await queries.invalidateQueries({ refetchType: "none" });
      await listAgain();
      await navigate({ to: "/console/support/$ticketId", params: { ticketId: id } });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Dialog
      title="Write to a customer"
      description="Their owners get it by email, and find it in their panel."
      open
      // What was typed is not lost by a click beside it.
      keep
      onOpenChange={(open) => !open && !busy && onClose()}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Send it
          </Button>
          <Button disabled={busy} onClick={onClose}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        aria-label="Write to a customer"
        onSubmit={write}
        className="flex flex-col gap-4"
      >
        <SelectField
          label="Customer"
          value={customerId}
          onChange={(e) => {
            setCustomerId(e.target.value);
            setProjectId("");
          }}
        >
          <option value="" disabled>
            Choose…
          </option>
          {customers.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <SelectField
            label="Project"
            disabled={projects.length === 0}
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
          >
            <option value="">None of them</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
          <SelectField
            label="About"
            value={topic}
            onChange={(e) => setTopic(Number(e.target.value) as TicketTopic)}
          >
            {topics.map((t) => (
              <option key={t} value={t}>
                {topicLabels[t]}
              </option>
            ))}
          </SelectField>
        </div>
        <Field
          label="Subject"
          required
          maxLength={150}
          autoComplete="off"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
        />
        <TextArea
          label="Text"
          required
          rows={6}
          maxLength={20_000}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
