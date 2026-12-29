// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetSwitchResponse, SwitchService } from "@innkeeper/api";
import { Button, Dialog, DialogClose, Field, Notice, SkeletonText, TextArea } from "@innkeeper/ui";
import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

/** What a customer has to change in a DNS that is not ours, as a letter (ADR-0064, decision 22). */
export function SwitchLetter({
  id,
  data,
  onChange,
}: {
  id: string;
  data: GetSwitchResponse;
  onChange: () => Promise<unknown>;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <Notice
      tone="info"
      title={
        data.customerName
          ? `${data.customerName} has to change something in the DNS`
          : "Somebody has to change something in the DNS"
      }
    >
      <p>
        That can wait, but has to be done before the old server is switched off.{" "}
        {data.letterAgainAt
          ? `They were told on ${formatTime(data.letterAt)}, and again on ${formatTime(data.letterAgainAt)}.`
          : data.letterAt
            ? `They were told on ${formatTime(data.letterAt)}. After a week, they are told once more by themselves.`
            : "Innkeeper has written down what."}
      </p>
      <Dialog
        title="The letter"
        description="It says what is in the DNS now, and what it shall be. Change it as you like."
        open={asking}
        onOpenChange={setAsking}
        trigger={
          <Button size="sm" className="mt-2">
            {data.letterAt ? "Read the letter again" : "Read the letter"}
          </Button>
        }
        footer={null}
      >
        {asking && (
          <Letter
            id={id}
            onSent={async () => {
              await onChange();
              setAsking(false);
            }}
          />
        )}
      </Dialog>
    </Notice>
  );
}

function Letter({ id, onSent }: { id: string; onSent: () => Promise<unknown> }) {
  const client = createClient(SwitchService, useTransport());
  const { data, error } = useQuery(
    SwitchService.method.getLetter,
    { id },
    { staleTime: Number.POSITIVE_INFINITY, gcTime: 0 },
  );
  const { busy, error: wrong, run } = useAction(onSent);
  const [subject, setSubject] = useState<string>();
  const [text, setText] = useState<string>();
  const [copied, setCopied] = useState(false);
  if (!data) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <SkeletonText lines={8} />
    );
  }
  if (!data.needed) {
    return <p>By now, nothing has to be changed any more.</p>;
  }
  const own = { subject: subject ?? data.subject, text: text ?? data.text };
  return (
    <div className="flex flex-col gap-4">
      <Field
        label="Subject"
        value={own.subject}
        maxLength={200}
        onChange={(e) => setSubject(e.target.value)}
      />
      <TextArea
        label="Text"
        className="min-h-80 font-mono text-xs"
        value={own.text}
        onChange={(e) => {
          setText(e.target.value);
          setCopied(false);
        }}
      />
      {data.whyNot && <Notice tone="info">{data.whyNot}</Notice>}
      {wrong && <Notice tone="danger">{wrong}</Notice>}
      <div className="flex flex-wrap items-center justify-end gap-2">
        <DialogClose asChild>
          <Button>Close</Button>
        </DialogClose>
        <Button
          onClick={async () => {
            await navigator.clipboard.writeText(`${own.subject}\n\n${own.text}`);
            setCopied(true);
          }}
        >
          {copied ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
          {copied ? "Copied" : "Copy it"}
        </Button>
        {!data.whyNot && (
          <Button
            variant="primary"
            busy={busy === "send"}
            disabled={!own.subject.trim() || !own.text.trim()}
            onClick={() =>
              run("send", async () => {
                const res = await client.sendLetters({ ids: [id], ...own });
                const why = res.held[0]?.why;
                if (why) throw new Error(why);
              })
            }
          >
            Send it to {data.customerName}
          </Button>
        )}
      </div>
    </div>
  );
}
