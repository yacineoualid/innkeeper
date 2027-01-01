// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FirewallService, type InsideAddress, InsideAddressSchema } from "@innkeeper/api";
import { Button, Dialog, Field, Notice, Rule } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { inWords } from "../../lib/format.ts";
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
  const form = useId();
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

  function close() {
    setAdding(false);
    setAddress("");
    setNote("");
    setProblem(undefined);
  }

  async function add(e: FormEvent) {
    e.preventDefault();
    if (!address.trim()) {
      setProblem("Enter an address, such as 10.0.0.5.");
      return;
    }
    if (await save("add", [...open, create(InsideAddressSchema, { address, note })])) close();
  }

  return (
    <Rule
      name="Private networks"
      holds={
        open.length === 0
          ? "Projects of customers reach none of them"
          : open.length === 1
            ? "Projects of customers reach one address there"
            : `Projects of customers reach ${inWords(open.length).toLowerCase()} addresses there`
      }
      action={canManage && <Button onClick={() => setAdding(true)}>Open an address…</Button>}
      below={
        (open.length > 0 || (problem && !adding)) && (
          <div className="flex flex-col gap-3">
            {open.length > 0 && (
              <ul
                aria-label="Open for customers’ projects"
                className="divide-y divide-line text-fg"
              >
                {open.map((a) => (
                  <li key={a.address} className="flex flex-wrap items-center gap-3 py-2">
                    <span className="font-mono text-xs break-all">{a.address}</span>{" "}
                    {a.note && <span className="text-fg-muted break-words">{a.note}</span>}{" "}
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
            )}
            {problem && !adding && <Notice tone="danger">{problem}</Notice>}
          </div>
        )
      }
    >
      Such as other machines at your provider. Those often trust whoever can reach them.
      <Dialog
        open={adding}
        onOpenChange={(now) => !now && close()}
        title="Open an address"
        description="All projects of customers on this server reach it then, on every port."
        footer={
          <>
            <Button onClick={close} disabled={busy !== ""}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy === "add"}>
              Open it
            </Button>
          </>
        }
      >
        <form
          id={form}
          aria-label="Open an address"
          noValidate
          onSubmit={(e) => void add(e)}
          className="flex flex-col gap-4"
        >
          <Field
            label="Address"
            value={address}
            onChange={(e) => setAddress(e.target.value)}
            hint="Such as 10.0.0.5, or a network such as 10.0.5.0/24."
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
          {problem && <Notice tone="danger">{problem}</Notice>}
        </form>
      </Dialog>
    </Rule>
  );
}
