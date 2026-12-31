// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { HostingService } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { checkName } from "../../lib/hosting.ts";
import { PlanChoice, usePlanChoice } from "../plans/PlanChoice.tsx";

/**
 * A form that creates a project: a hosting account with a plan, or with the
 * default limits, on the server Innkeeper chooses. It opens the new project.
 */
export function NewProject() {
  const transport = useTransport();
  const navigate = useNavigate();
  // The same query as the list, so it costs no extra request.
  const { data, refetch } = useQuery(HostingService.method.listAccounts);
  const choice = usePlanChoice();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const nameError = checkName(wanted);
    if (nameError) {
      setError(nameError);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(HostingService, transport).createAccount({
        name: wanted,
        planId: choice.plan?.id,
      });
      await refetch();
      if (res.account) {
        await navigate({
          to: "/panel/projects/$projectId/{-$section}/{-$item}/{-$part}",
          params: { projectId: res.account.id },
        });
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (data && data.servers.length === 0) {
    return (
      <Card title="New project">
        <Notice tone="info">
          Projects live on servers with the web role, and this installation has none yet. An
          administrator adds one in the Admin console, under Servers.
        </Notice>
      </Card>
    );
  }
  return (
    <Card title="New project">
      <form onSubmit={create} noValidate className="flex flex-col gap-4">
        <Field
          label="Name"
          hint="3 to 16 lowercase letters and digits, starting with a letter. It is also the project's user on the server, so it cannot be changed later."
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={16}
        />
        <PlanChoice {...choice} without="The usual limits. The Admin console has them." />
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button type="submit" variant="primary" busy={busy}>
            {!busy && <Plus aria-hidden size={16} />}
            Create project
          </Button>
        </div>
      </form>
    </Card>
  );
}
