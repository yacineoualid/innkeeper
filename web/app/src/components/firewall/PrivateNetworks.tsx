// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FirewallService, type InsideAddress, InsideAddressSchema } from "@innkeeper/api";
import { Button, Card, Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/**
 * What customers' projects reach in the private networks that a server is in: nothing, but for what
 * is opened here (ADR-0052, decision 19). Without customers it does not matter.
 */
export function PrivateNetworks({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  const { data } = useQuery(FirewallService.method.getFirewall, { nodeId }, { retry: false });
  const [adding, setAdding] = useState(false);
  const [address, setAddress] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();
  const open = data?.inside ?? [];
  if (!data || (!data.customers && open.length === 0)) return null;

  async function save(what: string, addresses: InsideAddress[]): Promise<boolean> {
    setBusy(what);
    setProblem(undefined);
    try {
      await stepUp(() =>
        createClient(FirewallService, transport).setInsideAddresses({ nodeId, addresses }),
      );
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
      return false;
    } finally {
      setBusy("");
      await queryClient.invalidateQueries();
    }
  }

  async function add(e: FormEvent) {
    e.preventDefault();
    if (!address.trim()) {
      setProblem("Enter an address, such as 10.0.0.5.");
      return;
    }
    if (await save("add", [...open, create(InsideAddressSchema, { address, note })])) {
      setAddress("");
      setNote("");
      setAdding(false);
    }
  }

  return (
    <Card
      title="Private networks"
      description="Projects of customers do not reach the private networks that this server is in, such as other machines at your provider. Those often trust whoever can reach them."
    >
      <div className="flex flex-col gap-4">
        {open.length > 0 ? (
          <ul aria-label="Open for customers’ projects" className="divide-y divide-line text-sm">
            {open.map((a) => (
              <li key={a.address} className="flex flex-wrap items-center gap-3 py-2">
                <span className="font-mono text-xs break-all">{a.address}</span>
                {a.note && <span className="text-fg-muted break-words">{a.note}</span>}
                {canManage && (
                  <Button
                    size="sm"
                    className="ms-auto"
                    busy={busy === a.address}
                    disabled={busy !== ""}
                    aria-label={`Close ${a.address}`}
                    onClick={() =>
                      void save(
                        a.address,
                        open.filter((o) => o !== a),
                      )
                    }
                  >
                    Close
                  </Button>
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-fg-muted">Nothing there is open for them.</p>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
        {canManage && !adding && (
          <div>
            <Button onClick={() => setAdding(true)}>Open an address</Button>
          </div>
        )}
        {canManage && adding && (
          <form
            aria-label="Open an address"
            noValidate
            onSubmit={(e) => void add(e)}
            className="flex flex-col gap-4 rounded-lg border border-line p-4"
          >
            <Field
              label="Address"
              value={address}
              onChange={(e) => setAddress(e.target.value)}
              hint="Such as 10.0.0.5, or a network such as 10.0.5.0/24. All projects of customers on this server reach it then, on every port."
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="What is there"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              maxLength={100}
              hint="So that you know in a year why it is open."
              autoComplete="off"
            />
            <div className="flex gap-2">
              <PrimaryButton busy={busy === "add"}>Open it</PrimaryButton>
              <Button
                onClick={() => {
                  setAdding(false);
                  setProblem(undefined);
                }}
              >
                Cancel
              </Button>
            </div>
          </form>
        )}
      </div>
    </Card>
  );
}
