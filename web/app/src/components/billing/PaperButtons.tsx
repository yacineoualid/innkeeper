// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { InvoiceService, PaperFormat } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { saveFile } from "../../lib/saveFile.ts";

/** Downloads the paper of a bill: for people, or its data for programs. */
export function PaperButtons({
  customerId,
  invoiceId,
  data = true,
}: {
  /** Undefined for a customer who is gone. */
  customerId?: string;
  invoiceId: string;
  /** It can have data for programs: the European format knows no taxes of the USA. */
  data?: boolean;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState<PaperFormat>();
  const [error, setError] = useState<string>();

  async function download(format: PaperFormat) {
    setBusy(format);
    setError(undefined);
    try {
      const client = createClient(InvoiceService, transport);
      const { paper } = customerId
        ? await client.readPaper({ customerId, invoiceId, format })
        : await client.readAnyPaper({ invoiceId, format });
      if (paper) saveFile(paper.name, paper.type, paper.content);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-2">
        <Button
          busy={busy === PaperFormat.PDF}
          disabled={busy !== undefined}
          onClick={() => void download(PaperFormat.PDF)}
        >
          Download the PDF
        </Button>
        {data && (
          <Button
            busy={busy === PaperFormat.XML}
            disabled={busy !== undefined}
            onClick={() => void download(PaperFormat.XML)}
          >
            Data for programs (XML)
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
