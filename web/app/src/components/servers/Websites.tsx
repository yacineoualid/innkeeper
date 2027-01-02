// SPDX-License-Identifier: AGPL-3.0-only

import { EdgeState, type NodeEdge } from "@innkeeper/api";
import { Badge, Button, Dialog, Notice, Rule } from "@innkeeper/ui";
import { useState } from "react";
import { formatDate, sentence } from "../../lib/format.ts";
import { certificateExpiry } from "../../lib/nodes.ts";

const holds = (edge: NodeEdge) => {
  const sites = `${edge.hosts} ${edge.hosts === 1 ? "address" : "addresses"}`;
  switch (edge.state) {
    case EdgeState.APPLYING:
      return "The edge gets its settings";
    case EdgeState.FAILED:
      return "The edge could not take its settings";
    default:
      return edge.hosts === 0 ? "It answers for no address yet" : `It answers for ${sites}`;
  }
};

/** A server's edge, which answers for its websites: how it is, and its certificates. */
export function Websites({ edge }: { edge: NodeEdge }) {
  const [open, setOpen] = useState(false);
  // They come with the one first that runs out first.
  const next = edge.certificates[0];
  return (
    <Rule
      name="Websites"
      holds={holds(edge)}
      action={
        edge.certificates.length > 0 && <Button onClick={() => setOpen(true)}>Certificates…</Button>
      }
    >
      <div className="flex flex-col gap-3">
        <p>
          {edge.issuing
            ? next?.notAfter
              ? `Certificates renew by themselves. The first one would run out on ${formatDate(next.notAfter)}.`
              : "Certificates come by themselves."
            : "It gets no certificates."}
        </p>
        {edge.message && edge.state !== EdgeState.READY && (
          <Notice tone={edge.state === EdgeState.FAILED ? "danger" : "warning"}>
            {sentence(edge.message)}
          </Notice>
        )}
      </div>
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title="Certificates"
        description={
          edge.certificatesTotal > edge.certificates.length
            ? `The ${edge.certificates.length} that run out first, of ${edge.certificatesTotal}.`
            : "Each is renewed long before it runs out."
        }
        footer={<Button onClick={() => setOpen(false)}>Close</Button>}
      >
        <div className="relative max-h-96 overflow-auto">
          <table className="w-full text-start text-sm">
            <caption className="sr-only">Certificates</caption>
            <thead className="text-fg-muted">
              <tr>
                <th scope="col" className="py-1.5 pe-4 text-start font-medium">
                  For
                </th>
                <th scope="col" className="py-1.5 pe-4 text-start font-medium">
                  From
                </th>
                <th scope="col" className="py-1.5 text-start font-medium">
                  Good until
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line border-t border-line">
              {edge.certificates.map((c) => {
                const expiry = certificateExpiry(c);
                return (
                  <tr key={`${c.host} ${c.issuer}`}>
                    <td className="py-1.5 pe-4 break-all">{c.host}</td>
                    <td className="py-1.5 pe-4">{c.issuer}</td>
                    <td className="py-1.5">
                      <span className="inline-flex flex-wrap items-center gap-2">
                        {c.notAfter && formatDate(c.notAfter)}
                        {expiry && <Badge tone={expiry.tone}>{expiry.label}</Badge>}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Dialog>
    </Rule>
  );
}
