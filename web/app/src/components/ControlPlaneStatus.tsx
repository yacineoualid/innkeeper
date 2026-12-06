// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { SystemService } from "@innkeeper/api";

/** One line that says whether the control plane answers, and its version. */
export function ControlPlaneStatus() {
  const { data, error, isPending } = useQuery(SystemService.method.getVersion);

  let dot = "bg-line-strong";
  let text = "Checking the control plane…";
  if (error) {
    dot = "bg-danger";
    text = "Control plane unreachable";
  } else if (!isPending && data) {
    dot = "bg-success";
    text = `Control plane ${data.version} · ${data.platform}`;
  }

  return (
    <p role="status" className="inline-flex items-center gap-2 text-sm text-fg-muted">
      <span aria-hidden className={`size-2 rounded-full ${dot}`} />
      {text}
    </p>
  );
}
