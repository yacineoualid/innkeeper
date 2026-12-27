// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { Profile, SetupService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";

/**
 * Turns an installation that has customers into a commercial one, and back while nobody has a
 * product (ADR-0045, decision 21).
 */
export function SellFromHere({ profile }: { profile: Profile }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [asked, setAsked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const sells = profile === Profile.COMMERCIAL_SHARED || profile === Profile.COMMERCIAL_SINGLE;
  if (!sells && profile !== Profile.PERSONAL_SHARED) return null;

  async function change() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SetupService, transport).sellFromHere({ sell: !sells });
      setAsked(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await queries.invalidateQueries();
      setBusy(false);
    }
  }

  if (!asked) {
    return (
      <div>
        <Button onClick={() => setAsked(true)}>
          {sells ? "Stop selling…" : "Sell from this server…"}
        </Button>
      </div>
    );
  }
  return (
    <Notice tone="info" title={sells ? "Stop selling" : "Sell from this server"}>
      <div className="flex flex-col gap-3">
        {sells ? (
          <p>
            This is possible while no customer has a product, and as long as you wrote no bill:
            bills have to be kept for years. Sales is out of sight then. Your products, prices and
            terms are kept, as are your customers and their projects.
          </p>
        ) : (
          <>
            <p>
              The console gets <strong>Sales</strong>: products with prices, your terms, and who
              sells. You can give your customers products from then on.
            </p>
            <p>
              Your customers and their projects stay as they are, and nobody pays anything by this.
              You can go back until you write the first bill.
            </p>
          </>
        )}
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" busy={busy} onClick={() => void change()}>
            {sells ? "Stop selling" : "Sell from this server"}
          </Button>
          <Button onClick={() => setAsked(false)} disabled={busy}>
            Cancel
          </Button>
        </div>
        {error && <p className="font-medium text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}
