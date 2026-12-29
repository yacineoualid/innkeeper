// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type NameServer } from "@innkeeper/api";
import { Badge, Button, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { useSide } from "../../lib/side.tsx";
import { useAction } from "../domains/useAction.ts";

/**
 * Names of a brand's own for the name servers that are here (ADR-0067, decision 20). They are used only
 * once each leads there: otherwise the domains of its customers would be gone.
 */
export function BrandNameServers({
  brand: b,
  onChange,
  onClose,
}: {
  brand: Brand;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const client = createClient(BrandService, useTransport());
  const { resellerId, staff } = useSide();
  const { busy, error, run } = useAction(async () => undefined);
  const [text, setText] = useState(b.nameServers.join("\n"));
  const [found, setFound] = useState<NameServer[]>();
  const names = text.split(/[\s,;]+/).filter(Boolean);
  const ready = !!found && found.every((n) => n.leadsThere);

  function look(event: FormEvent) {
    event.preventDefault();
    void run("look", async () =>
      setFound((await client.lookAtNameServers({ names, resellerId })).names),
    );
  }

  const use = (of: string[]) =>
    void run(
      of.length > 0 ? "use" : "none",
      () => client.setNameServers({ id: b.id, names: of }),
      async () => {
        await onChange();
        onClose();
      },
    );

  return (
    <form
      onSubmit={look}
      aria-label={`Name servers of ${b.name}`}
      noValidate
      className="flex flex-col gap-4"
    >
      <TextArea
        label="Names of the name servers"
        hint="One on each line, such as ns1.example.net and ns2.example.net. They are the same servers under other names. Its customers read them where they registered their domains."
        rows={3}
        spellCheck={false}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setFound(undefined);
        }}
      />
      {found && (
        <div className="flex flex-col gap-3">
          <p>
            {ready
              ? "All of them lead here."
              : "Enter these where the DNS of the domain is, and look again."}
          </p>
          <ul aria-label="Where the names lead" className="flex flex-col divide-y divide-line">
            {found.map((n) => (
              <li key={n.name} className="flex flex-col gap-1 py-2">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="font-medium break-all">{n.name}</span>
                  <Badge tone={n.leadsThere ? "success" : "warning"}>
                    {n.leadsThere ? "Leads there" : "Does not lead there"}
                  </Badge>
                </span>
                <span className="font-mono text-sm break-all">
                  {n.addresses.map((a) => `${a.includes(":") ? "AAAA" : "A"} ${a}`).join(", ")}
                </span>
                {!n.leadsThere && n.found.length > 0 && (
                  <span className="text-sm text-fg-muted">
                    It leads to {n.found.join(" and ")} now.
                  </span>
                )}
              </li>
            ))}
          </ul>
          <Notice tone="info">
            If the names are below the domain itself, its registrar needs them with their addresses,
            too, mostly called host names or glue records.
          </Notice>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        {ready ? (
          <Button variant="primary" busy={busy === "use"} onClick={() => use(names)}>
            Use them
          </Button>
        ) : (
          <Button type="submit" variant="primary" busy={busy === "look"}>
            {found ? "Look again" : "Look where they lead"}
          </Button>
        )}
        {b.nameServers.length > 0 && (
          <Button busy={busy === "none"} onClick={() => use([])}>
            {staff ? "Use your own names" : "Use the names of your host"}
          </Button>
        )}
        <Button disabled={busy !== ""} onClick={onClose}>
          Close
        </Button>
      </div>
    </form>
  );
}
