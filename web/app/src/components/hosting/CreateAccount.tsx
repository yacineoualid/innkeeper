// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, HostingService } from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  checkName,
  describeServer,
  draftFrom,
  type LimitsDraft,
  limitsFrom,
} from "../../lib/hosting.ts";
import { PlanChoice, usePlanChoice } from "../plans/PlanChoice.tsx";
import { LimitsFields } from "./LimitsFields.tsx";

/** A form that creates a hosting account on a web server. */
export function CreateAccount() {
  const transport = useTransport();
  // The same query as the list, so it costs no extra request.
  const { data, refetch } = useQuery(HostingService.method.listAccounts);
  const servers = data?.servers ?? [];
  const choice = usePlanChoice();
  const plan = choice.plan;
  const [name, setName] = useState("");
  const [nodeId, setNodeId] = useState("");
  const [edited, setEdited] = useState<LimitsDraft>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<Account>();
  // Until the limits are edited, the form shows the defaults.
  const draft = edited ?? draftFrom(data?.defaultLimits);

  async function create(event: FormEvent) {
    event.preventDefault();
    setCreated(undefined);
    const wanted = name.trim();
    const nameError = checkName(wanted);
    if (nameError) {
      setError(nameError);
      return;
    }
    const parsed = limitsFrom(plan ? draftFrom(data?.defaultLimits) : draft);
    if ("error" in parsed) {
      setError(parsed.error);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(HostingService, transport).createAccount({
        name: wanted,
        nodeId,
        ...(plan ? { planId: plan.id } : { limits: parsed.limits }),
      });
      setCreated(res.account);
      setName("");
      await refetch();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (data && servers.length === 0) {
    return (
      <Card title="Create an account">
        <Notice tone="info">
          Accounts live on servers with the web role, and this installation has none yet.{" "}
          <Link to="/console/servers" className="font-medium underline">
            Add a web server
          </Link>{" "}
          first.
        </Notice>
      </Card>
    );
  }

  return (
    <Card title="Create an account">
      <form onSubmit={create} noValidate className="flex flex-col gap-4">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label="Name"
            hint="The Linux user name: 3 to 16 lowercase letters and digits, starting with a letter. It cannot be changed later."
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            maxLength={16}
          />
          <SelectField
            label="Server"
            hint="Innkeeper chooses an online server with the fewest accounts."
            value={nodeId}
            onChange={(e) => setNodeId(e.target.value)}
          >
            <option value="">Let Innkeeper choose</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {describeServer(s)}
              </option>
            ))}
          </SelectField>
        </div>
        <PlanChoice {...choice} without="What this project may have is said below." />
        {!plan && (
          <LimitsFields
            legend="Limits"
            draft={draft}
            diskLimited={servers.some((s) => s.diskLimited && (nodeId === "" || s.id === nodeId))}
            onChange={setEdited}
          />
        )}
        <div>
          <Button type="submit" variant="primary" busy={busy} disabled={!data}>
            {!busy && <Plus aria-hidden size={14} />}
            Create account
          </Button>
        </div>
      </form>
      <div className="mt-3 flex flex-col gap-3">
        {error && <Notice tone="danger">{error}</Notice>}
        {created && (
          <Notice tone="info">
            {created.name} was created on {created.nodeName} with UID {created.uid}. The server
            makes the Linux user as soon as it gets the change; the list shows when it is ready.
          </Notice>
        )}
      </div>
    </Card>
  );
}
