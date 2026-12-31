// SPDX-License-Identifier: AGPL-3.0-only

import type { DescMessage, MessageInitShape } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import { TransportProvider, useQuery, useTransport } from "@connectrpc/connect-query";
import { SellerService, type SellingFirm } from "@innkeeper/api";
import { type ReactNode, useEffect, useState, useSyncExternalStore } from "react";

/**
 * Several firms can sell on one server (ADR-0069). Each call about sales says whose they are. The pages do
 * not do that one by one, as one of them would forget it: whatever is inside ForFirm asks for that firm. If it
 * is that of a reseller, lists of customers, projects and plans are theirs, too.
 */
export function ForFirm({
  id,
  resellerId = "",
  children,
}: {
  id: string;
  /** Whose firm it is; empty for the host's. */
  resellerId?: string;
  children: ReactNode;
}) {
  const transport = useTransport();
  return (
    <TransportProvider transport={id ? namingFirm(transport, id, resellerId) : transport}>
      {children}
    </TransportProvider>
  );
}

const kept = new WeakMap<Transport, Map<string, Transport>>();

/**
 * The transport that names a firm in each request that can name one and does not. It is the same one each
 * time, as what was read is kept by it: what one firm has is never shown for another.
 */
export function namingFirm(transport: Transport, id: string, resellerId = ""): Transport {
  const known = kept.get(transport) ?? new Map<string, Transport>();
  kept.set(transport, known);
  const key = `${id} ${resellerId}`;
  const there = known.get(key);
  if (there) return there;
  const names = { seller_id: id, reseller_id: resellerId };
  const made: Transport = {
    unary: (method, signal, timeout, header, input, values) =>
      transport.unary(method, signal, timeout, header, named(method.input, input, names), values),
    stream: (method, signal, timeout, header, input, values) =>
      transport.stream(method, signal, timeout, header, each(method.input, input, names), values),
  };
  known.set(key, made);
  return made;
}

function named<I extends DescMessage>(
  type: I,
  input: MessageInitShape<I>,
  names: Record<string, string>,
): MessageInitShape<I> {
  const said = input as Record<string, unknown>;
  const more = type.fields.filter((f) => names[f.name] && !said[f.localName]);
  if (more.length === 0) return input;
  const filled = Object.fromEntries(more.map((f) => [f.localName, names[f.name]]));
  return { ...input, ...filled } as MessageInitShape<I>;
}

async function* each<I extends DescMessage>(
  type: I,
  input: AsyncIterable<MessageInitShape<I>>,
  names: Record<string, string>,
) {
  for await (const one of input) yield named(type, one, names);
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
const watching = new Set<() => void>();
const keptFirm = () => sessionStorage.getItem(key) ?? "";

function keepFirm(id: string) {
  sessionStorage.setItem(key, id);
  for (const tell of watching) tell();
}

/**
 * The firm at which somebody looks, kept for this tab. An address can name one, such as that in an email about
 * its sales.
 */
export function useFirmChoice(inAddress = "", enabled = true) {
  const all = useFirms(enabled);
  const [chosen, setChosen] = useState(() => inAddress || keptFirm());
  const choose = (id: string) => {
    keepFirm(id);
    setChosen(id);
  };
  useEffect(() => {
    if (!inAddress) return;
    keepFirm(inAddress);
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

/** Whether the firm that is chosen sells domains: only the first one does. */
export function useSellsDomains(enabled: boolean): boolean {
  const { firms } = useFirms(enabled);
  const id = useSyncExternalStore((tell) => {
    watching.add(tell);
    return () => watching.delete(tell);
  }, keptFirm);
  return (firms.find((f) => f.id === id) ?? firms[0])?.first ?? true;
}
