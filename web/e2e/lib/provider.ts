// SPDX-License-Identifier: AGPL-3.0-only

import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { settings } from "./settings.ts";

/** What a made-up provider was asked. */
export interface Asked {
  key: string;
  /** All of it, as it came. */
  raw: string;
  messages: { role: string; content: string | null }[];
  tools: string[];
  answersInForm: boolean;
}

export interface Reply {
  text?: string;
  calls?: { name: string; input: unknown }[];
}

/**
 * A provider of language models on this machine, which says what a test wants and remembers
 * what it was sent. It speaks the interface that OpenAI began, as Ollama and vLLM do.
 */
export class MadeUpProvider {
  readonly asked: Asked[] = [];
  #server: Server;
  #reply: (asked: Asked, times: number) => Reply = () => ({ text: "Hello." });

  constructor(models: string[]) {
    this.#server = createServer((req, res) => {
      const chunks: Buffer[] = [];
      req.on("data", (c: Buffer) => chunks.push(c));
      req.on("end", () => {
        if (req.method === "GET" && req.url === "/v1/models") {
          res.setHeader("Content-Type", "application/json");
          res.end(JSON.stringify({ data: models.map((id, i) => ({ id, created: 9 - i })) }));
          return;
        }
        if (req.method !== "POST" || req.url !== "/v1/chat/completions") {
          res.statusCode = 404;
          res.end();
          return;
        }
        const raw = Buffer.concat(chunks).toString("utf8");
        const body = JSON.parse(raw) as {
          messages: Asked["messages"];
          tools?: { function: { name: string } }[];
          response_format?: unknown;
        };
        const one: Asked = {
          key: req.headers.authorization ?? "",
          raw,
          messages: body.messages,
          tools: (body.tools ?? []).map((t) => t.function.name),
          answersInForm: body.response_format !== undefined,
        };
        this.asked.push(one);
        const { text = "", calls = [] } = this.#reply(one, this.asked.length);
        res.setHeader("Content-Type", "text/event-stream");
        const send = (delta: unknown, finish: string | null = null) =>
          res.write(
            `data: ${JSON.stringify({ choices: [{ index: 0, delta, finish_reason: finish }] })}\n\n`,
          );
        // In small pieces, as a model writes.
        for (const piece of text.match(/[\s\S]{1,7}/g) ?? []) send({ content: piece });
        calls.forEach((c, index) => {
          send({
            tool_calls: [
              {
                index,
                id: `call-${this.asked.length}-${index}`,
                type: "function",
                function: { name: c.name, arguments: JSON.stringify(c.input) },
              },
            ],
          });
        });
        send({}, calls.length > 0 ? "tool_calls" : "stop");
        const usage = { prompt_tokens: Math.ceil(raw.length / 4), completion_tokens: 50 };
        res.write(`data: ${JSON.stringify({ choices: [], usage })}\n\n`);
        res.end("data: [DONE]\n\n");
      });
    });
  }

  /** Begins to listen on this machine only, and returns its address as the server has it. */
  async start(): Promise<string> {
    await new Promise<void>((resolve) => this.#server.listen(0, "127.0.0.1", resolve));
    return `http://${settings.thisMachine}:${(this.#server.address() as AddressInfo).port}/v1`;
  }

  /** Forgets what it was asked, and answers like this from now on. */
  says(reply: (asked: Asked, times: number) => Reply) {
    this.asked.length = 0;
    this.#reply = reply;
  }

  async stop() {
    this.#server.closeAllConnections();
    await new Promise((resolve) => this.#server.close(resolve));
  }
}

/** What the tools showed, or said why they did not, in order. */
export function results(asked: Asked | undefined): string[] {
  return (asked?.messages ?? []).filter((m) => m.role === "tool").map((m) => m.content ?? "");
}

/** The last thing that a tool showed, as JSON. */
export function shown(asked: Asked): Record<string, unknown> {
  return JSON.parse(results(asked).at(-1) ?? "{}") as Record<string, unknown>;
}

/** The ID of what has a name, in a list that a tool showed. */
export function idOf(list: unknown, name: string): string {
  return (
    ((list ?? []) as { id: string; name: string }[]).find((x) => x.name === name)?.id ?? "none"
  );
}
