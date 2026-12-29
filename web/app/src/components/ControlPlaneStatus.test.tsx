// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { GetVersionResponseSchema, SystemService } from "@innkeeper/api";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ControlPlaneStatus } from "./ControlPlaneStatus.tsx";

function renderWith(getVersion: () => unknown, brief = false) {
  const transport = createRouterTransport(({ service }) => {
    service(SystemService, { getVersion: getVersion as never });
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={client}>
        <ControlPlaneStatus brief={brief} />
      </QueryClientProvider>
    </TransportProvider>,
  );
}

describe("ControlPlaneStatus", () => {
  it("shows the control plane version", async () => {
    renderWith(() =>
      create(GetVersionResponseSchema, { version: "0.1.0", platform: "linux/arm64" }),
    );
    expect(await screen.findByText("Control plane 0.1.0 · linux/arm64")).toBeInTheDocument();
  });

  it("says when the control plane does not answer", async () => {
    renderWith(() => {
      throw new ConnectError("connection refused", Code.Unavailable);
    });
    expect(await screen.findByText("Control plane unreachable")).toBeInTheDocument();
  });

  it("tells customers nothing of versions", async () => {
    const { container } = renderWith(
      () => create(GetVersionResponseSchema, { version: "0.1.0", platform: "linux/arm64" }),
      true,
    );
    await waitFor(() => expect(container.querySelector(".bg-success")).not.toBeNull());
    expect(screen.getByRole("status")).toHaveTextContent(/^The panel is up$/);
  });
});
