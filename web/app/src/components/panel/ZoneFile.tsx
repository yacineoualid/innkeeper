// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { ZoneService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import type { ZoneRecord } from "../../lib/zones.ts";

const maxFile = 1024 * 1024;

/** A button that reads the records of a zone file from another provider. */
export function ZoneFileInput({
  projectId,
  domain,
  onRead,
}: {
  projectId: string;
  domain: string;
  onRead: (records: ZoneRecord[], leftOut: string[]) => void;
}) {
  const transport = useTransport();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function read(file: File) {
    setError(undefined);
    if (file.size > maxFile) {
      setError("This file is too large for a zone file.");
      return;
    }
    setBusy(true);
    try {
      const res = await createClient(ZoneService, transport).readZoneFile({
        projectId,
        domain,
        file: await file.text(),
      });
      onRead(res.records, res.leftOut);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <input
        ref={input}
        type="file"
        aria-label="Zone file"
        accept=".txt,.zone,.db,text/plain,text/dns"
        className="sr-only"
        tabIndex={-1}
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = "";
          if (file) void read(file);
        }}
      />
      <div>
        <Button busy={busy} onClick={() => input.current?.click()}>
          Take over a zone file
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** Gives the browser a text to save as a file. */
export function saveText(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}
