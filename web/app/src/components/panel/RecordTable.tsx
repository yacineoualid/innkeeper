// SPDX-License-Identifier: AGPL-3.0-only

import { Badge, cx } from "@innkeeper/ui";
import type { ReactNode } from "react";
import {
  type Change,
  changeOf,
  fullName,
  type Row,
  shownData,
  ttlLabel,
  type ZoneRecord,
} from "../../lib/zones.ts";

const changes: Record<Change, { label: string; tone: "success" | "info" | "warning" }> = {
  new: { label: "New", tone: "success" },
  changed: { label: "Changed", tone: "info" },
  removed: { label: "Removed", tone: "warning" },
};

/** Records with their whole names, and what is done to each. */
export function RecordTable({
  domain,
  label,
  rows,
  problems,
  actions,
}: {
  domain: string;
  label: string;
  rows: Row[];
  /** What is wrong with a row, by its key. */
  problems?: Map<string, string>;
  actions?: (row: Row) => ReactNode;
}) {
  return (
    <div className="overflow-x-auto">
      <table aria-label={label} className="w-full text-start text-sm">
        <thead className="text-fg-muted">
          <tr>
            <th scope="col" className="py-2 pe-3 text-start font-medium">
              Name
            </th>
            <th scope="col" className="px-3 py-2 text-start font-medium max-sm:hidden">
              Type
            </th>
            <th scope="col" className="px-3 py-2 text-start font-medium max-sm:hidden">
              Value
            </th>
            <th scope="col" className="px-3 py-2 text-start font-medium max-sm:hidden">
              TTL
            </th>
            {actions && (
              <th scope="col" className="py-2 ps-3">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const change = changeOf(row);
            const r = row.record;
            const gone = change === "removed" && "line-through opacity-60";
            const problem = problems?.get(row.key);
            return (
              <tr key={row.key} className="border-line border-t align-top">
                <th scope="row" className="py-2 pe-3 text-start font-normal sm:min-w-40">
                  <RecordName domain={domain} record={r} className={gone || ""} />
                  {change && (
                    <span className="ms-2">
                      <Badge tone={changes[change].tone}>{changes[change].label}</Badge>
                    </span>
                  )}
                  {/* A phone has no room for columns. */}
                  <span className={cx("mt-1 block font-mono text-xs break-all sm:hidden", gone)}>
                    {r.type} {shownData(r)}
                  </span>
                  {problem && (
                    <p role="alert" className="mt-1 text-xs font-medium text-danger-fg">
                      {problem}
                    </p>
                  )}
                </th>
                <td className={cx("px-3 py-2 font-mono text-xs leading-5 max-sm:hidden", gone)}>
                  {r.type}
                </td>
                <td
                  className={cx(
                    "min-w-48 px-3 py-2 font-mono text-xs leading-5 break-all max-sm:hidden",
                    gone,
                  )}
                >
                  {shownData(r)}
                </td>
                <td className={cx("px-3 py-2 whitespace-nowrap text-fg-muted max-sm:hidden", gone)}>
                  {ttlLabel(r.ttl)}
                </td>
                {actions && (
                  <td className="py-1.5 ps-3 text-end whitespace-nowrap">{actions(row)}</td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** A record's whole name, with the part that is the domain's in a quieter colour. */
function RecordName({
  domain,
  record,
  className,
}: {
  domain: string;
  record: ZoneRecord;
  className: string;
}) {
  if (record.name === "@") {
    return <span className={cx("break-all", className)}>{fullName(domain, "@")}</span>;
  }
  return (
    <span className={cx("break-all", className)}>
      {record.name}
      <span className="text-fg-muted">.{domain}</span>
    </span>
  );
}
