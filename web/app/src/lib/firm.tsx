// SPDX-License-Identifier: AGPL-3.0-only

import type { DescMessage, MessageInitShape } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import { TransportProvider, useQuery, useTransport } from "@connectrpc/connect-query";
import { SellerService, type SellingFirm } from "@innkeeper/api";
import { type ReactNode, useEffect, useState } from "react";

/**
 * Several firms can sell on one server (ADR-0069). Each call about sales says whose they are. The pages do
 * not do that one by one, as one of them would forget it: whatever is inside ForFirm asks for that firm.
 */
export function ForFirm({ id, children }: { id: string; children: ReactNode }) {
  const transport = useTransport();
  return (
    <TransportProvider transport={id ? namingFirm(transport, id) : transport}>
      {children}
    </TransportProvider>
  );
}

const kept = new WeakMap<Transport, Map<string, Transport>>();

/**
 * The transport that names a firm in each request that can name one and does not. It is the same one each
 * time, as what was read is kept by it: what one firm has is never shown for another.
 */
export function namingFirm(transport: Transport, id: string): Transport {
  const known = kept.get(transport) ?? new Map<string, Transport>();
  kept.set(transport, known);
  const there = known.get(id);
  if (there) return there;
  const made: Transport = {
    unary: (method, signal, timeout, header, input, values) =>
      transport.unary(method, signal, timeout, header, named(method.input, input, id), values),
    stream: (method, signal, timeout, header, input, values) =>
      transport.stream(method, signal, timeout, header, each(method.input, input, id), values),
  };
  known.set(id, made);
  return made;
}

function named<I extends DescMessage>(
  type: I,
  input: MessageInitShape<I>,
  id: string,
): MessageInitShape<I> {
  if (!type.fields.some((f) => f.name === "seller_id")) return input;
  const { sellerId } = input as { sellerId?: string };
  return sellerId ? input : ({ ...input, sellerId: id } as MessageInitShape<I>);
}

async function* each<I extends DescMessage>(
  type: I,
  input: AsyncIterable<MessageInitShape<I>>,
  id: string,
) {
  for await (const one of input) yield named(type, one, id);
}

/** The firms that sell here, if there are several: otherwise nobody has to choose, or to read of it. */
export function useFirms(enabled = true) {
  const { data, isPending, refetch } = useQuery(
    SellerService.method.listSellers,
    {},
    { enabled, retry: false },
  );
  const all = data?.sellers ?? [];
  return { firms: all.length > 1 ? all : [], isPending: enabled && isPending, refetch };
}

export const firmName = (f: Pick<SellingFirm, "name"> | undefined) => f?.name || "Your own";

const key = "innkeeper.firm";

/**
 * The firm at which somebody looks, kept for this tab. An address can name one, such as that in an email about
 * its sales.
 */
export function useFirmChoice(inAddress = "") {
  const all = useFirms();
  const [chosen, setChosen] = useState(() => inAddress || (sessionStorage.getItem(key) ?? ""));
  const choose = (id: string) => {
    sessionStorage.setItem(key, id);
    setChosen(id);
  };
  useEffect(() => {
    if (!inAddress) return;
    sessionStorage.setItem(key, inAddress);
    setChosen(inAddress);
  }, [inAddress]);
  return {
    ...all,
    firm: all.firms.find((f) => f.id === chosen) ?? all.firms[0],
    /** Somebody chose one, and nobody knows yet which it is. */
    waits: chosen !== "" && all.isPending,
    choose,
  };
}
