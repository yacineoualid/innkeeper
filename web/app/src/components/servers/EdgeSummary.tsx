// SPDX-License-Identifier: AGPL-3.0-only

import { EdgeState, type NodeEdge } from "@innkeeper/api";
import { Badge } from "@innkeeper/ui";
import { formatTime, sentence } from "../../lib/format.ts";
import { certificateExpiry, describeEdge, describeEdgeState } from "../../lib/nodes.ts";

/** A server's edge: its state, whether it gets certificates, and its certificates. */
export function EdgeSummary({ edge, server }: { edge: NodeEdge; server: string }) {
  const { label, tone } = describeEdgeState(edge.state);
  return (
    <section aria-label={`Edge of ${server}`} className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-sm font-medium">Edge</h3>
        <Badge tone={tone}>{label}</Badge>
      </div>
      {edge.message && edge.state !== EdgeState.READY && (
        <p className="text-sm">{sentence(edge.message)}</p>
      )}
      <p className="text-xs text-fg-muted">
        {describeEdge(edge)}
        {edge.reportedAt && ` · Reported ${formatTime(edge.reportedAt)}`}
      </p>
      {edge.certificates.length > 0 && (
        // relative: keeps the sr-only caption inside the scroll area on phones.
        <div className="relative overflow-x-auto">
          <table className="w-full text-start text-sm">
            <caption className="sr-only">Certificates of {server}</caption>
            <thead className="text-xs text-fg-muted">
              <tr>
                <th scope="col" className="py-1 pe-4 font-medium">
                  Site
                </th>
                <th scope="col" className="py-1 pe-4 font-medium">
                  Issued by
                </th>
                <th scope="col" className="py-1 font-medium">
                  Valid until
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {edge.certificates.map((c) => {
                const expiry = certificateExpiry(c);
                return (
                  <tr key={`${c.host} ${c.issuer}`}>
                    <td className="py-1 pe-4 break-all">{c.host}</td>
                    <td className="py-1 pe-4">{c.issuer}</td>
                    <td className="py-1">
                      <span className="inline-flex flex-wrap items-center gap-2">
                        {formatTime(c.notAfter)}
                        {expiry && <Badge tone={expiry.tone}>{expiry.label}</Badge>}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
