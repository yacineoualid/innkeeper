// SPDX-License-Identifier: AGPL-3.0-only

import { create, type DescMessage, type DescMethod, type DescService } from "@bufbuild/protobuf";
import { MethodOptions_IdempotencyLevel } from "@bufbuild/protobuf/wkt";
import {
  Code,
  ConnectError,
  type ConnectRouter,
  createRouterTransport,
  type ServiceImpl,
  type Transport,
} from "@connectrpc/connect";
import * as api from "@innkeeper/api";
import { noteChange } from "../src/lib/changes.ts";
import { answers } from "./answers/index.ts";

/** What a service of the show house answers: some of its methods, or all. */
export interface Made {
  service: DescService;
  own: Record<string, unknown>;
}

/** Made-up answers of a service. */
export const made = <S extends DescService>(service: S, own: Partial<ServiceImpl<S>>): Made => ({
  service,
  own: own as Record<string, unknown>,
});

declare global {
  interface Window {
    /** What the pages asked for and nobody has made up yet, such as "GuardService.listBans". */
    showUnanswered?: Set<string>;
    /** What was made up and the API does not know, such as "ListNodesResponse.nodes.colour". */
    showUnknown?: Set<string>;
  }
}

const isService = (x: unknown): x is DescService =>
  typeof x === "object" && x !== null && "kind" in x && x.kind === "service";

/** Whether a method only reads, as the API says it. */
const reads = (m: DescMethod) => m.idempotency === MethodOptions_IdempotencyLevel.NO_SIDE_EFFECTS;

/**
 * Answers in the browser itself, without a server. A question that has no made-up answer gets an
 * empty one, so that every page is there, if only with nothing in it. A change that nobody has made
 * up is refused, as a button that seems to work would be a lie.
 */
export function showTransport(): Transport {
  const known = new Map<string, Record<string, unknown>>();
  for (const { service, own } of answers()) {
    known.set(service.typeName, { ...known.get(service.typeName), ...own });
  }
  window.showUnanswered = new Set();
  window.showUnknown = new Set();
  return createRouterTransport(
    (router: ConnectRouter) => {
      for (const service of (Object.values(api) as unknown[]).filter(isService)) {
        const own = known.get(service.typeName) ?? {};
        const all: Record<string, unknown> = {};
        for (const m of service.methods) {
          const answer = own[m.localName];
          all[m.localName] = answer ? checked(m, answer as Answer) : nobody(service, m);
        }
        router.service(service, all as Partial<ServiceImpl<DescService>>);
      }
    },
    { transport: { interceptors: [noteChange] } },
  );
}

type Answer = (...args: unknown[]) => unknown;

/**
 * Notes down what an answer says that the API has no field for: TypeScript does not see it in what
 * a function returns, and the page would only show less.
 */
function checked(m: DescMethod, answer: Answer): Answer {
  if (m.methodKind !== "unary") return answer;
  return (...args) => {
    const said = answer(...args);
    note(m.output, said, m.output.name);
    return said;
  };
}

function note(message: DescMessage, value: unknown, at: string) {
  if (typeof value !== "object" || value === null || "$typeName" in value) return;
  for (const [key, inside] of Object.entries(value)) {
    const field = message.fields.find((f) => f.localName === key);
    const oneof = message.oneofs.some((o) => o.localName === key);
    if (!field && !oneof) window.showUnknown?.add(`${at}.${key}`);
    if (!field?.message) continue;
    for (const v of Array.isArray(inside) ? inside : [inside]) {
      note(field.message, v, `${at}.${key}`);
    }
  }
}

/** The answer to what nobody has made up. */
function nobody(service: DescService, m: DescMethod) {
  const name = `${service.name}.${m.localName}`;
  if (m.methodKind !== "unary") {
    return async function* () {
      window.showUnanswered?.add(name);
      yield* [];
    };
  }
  return () => {
    window.showUnanswered?.add(name);
    if (reads(m)) return create(m.output);
    throw new ConnectError("The show house cannot do that yet.", Code.Unimplemented);
  };
}
