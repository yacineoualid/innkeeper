// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Need,
  OrderService,
  OrderState,
  type ReadShopResponse,
  ShopLooks,
  type ShopSettings,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  type Check,
  Checks,
  ChoiceGroup,
  Dialog,
  NeedsYou,
  Notice,
  needButton,
  PageHead,
  Rule,
  Rules,
  Switch,
  textLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { inWords } from "../../lib/format.ts";
import { needAbout } from "../../lib/shop.ts";
import { UnwelcomeList } from "./UnwelcomeList.tsx";

/** How the shop works, and what it needs before people can order for themselves (ADR-0051, decision 1). */
export function ShopPage({
  canManage,
  ofReseller = false,
}: {
  canManage: boolean;
  /** It is that of a reseller, for whom some of it is up to their host. */
  ofReseller?: boolean;
}) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(OrderService.method.readShop);
  const waiting = (useQuery(OrderService.method.listOrders).data?.orders ?? []).filter(
    (o) => o.state === OrderState.REVIEW,
  ).length;
  const [window, setWindow] = useState<"looks" | "open">();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();
  const open = data?.settings?.open ?? false;
  const wait = data?.settings?.waitForDebits ?? false;
  const looks = data?.settings?.looks || ShopLooks.SIGNS;
  const must = data?.needs.filter((n) => !n.advice) ?? [];
  const advice = data?.needs.filter((n) => n.advice) ?? [];
  const missing = must.filter((n) => !n.met).length;

  async function set(change: Partial<Pick<ShopSettings, "open" | "waitForDebits" | "looks">>) {
    setBusy(true);
    setFailed(undefined);
    try {
      const settings = { open, waitForDebits: wait, looks, ...change };
      await createClient(OrderService, transport).setShop({ settings });
      await refetch();
      setWindow(undefined);
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Shop"
        status={
          data && <Badge tone={open ? "success" : "neutral"}>{open ? "Open" : "Closed"}</Badge>
        }
        actions={
          data &&
          canManage && (
            <Button
              variant={open ? "secondary" : "primary"}
              busy={busy && window === undefined}
              disabled={!open && !data.ready}
              onClick={() => setWindow("open")}
            >
              {open ? "Close the shop…" : "Open the shop…"}
            </Button>
          )
        }
      >
        {data && <How shop={data} open={open} missing={missing} canManage={canManage} />}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {/* Emails about orders led here before these had a page of their own. */}
      {waiting > 0 && (
        <NeedsYou
          needs={[
            {
              id: "orders",
              title:
                waiting === 1
                  ? "An order waits for your word"
                  : `${inWords(waiting)} orders wait for your word`,
              action: (
                <Link
                  to="/console/sales/{-$section}"
                  params={{ section: "orders" }}
                  className={needButton}
                >
                  To the orders
                </Link>
              ),
            },
          ]}
        />
      )}
      {data && open && !data.ready && (
        <Notice tone="warning">
          It is open, and something is missing by now. Look at the list below.
        </Notice>
      )}
      {missing > 0 && (
        <Needs title="What a shop needs" needs={must} ofReseller={ofReseller} missing={missing} />
      )}
      {data && (
        <Rules label="How your shop works">
          <Rule
            name="Which first orders wait for you"
            holds={looksSay[looks].holds}
            action={
              canManage && (
                <Button
                  aria-label="Change… Which first orders wait for you"
                  onClick={() => setWindow("looks")}
                >
                  Change…
                </Button>
              )
            }
          >
            {looksSay[looks].means}
            {data.lookedAt > 0 && ` ${accepted(data)}`}
          </Rule>
          <Rule
            name="Direct debits"
            holds={
              wait
                ? "An order counts once the money is there"
                : "An order counts as soon as the debit is on its way"
            }
            action={
              canManage && (
                <Switch
                  label="Wait for the money of direct debits"
                  hideLabel
                  checked={wait}
                  disabled={busy}
                  onChange={(on) => void set({ waitForDebits: on })}
                />
              )
            }
          >
            That the money is there takes about a week.
          </Rule>
        </Rules>
      )}
      {failed && !window && <Notice tone="danger">{failed}</Notice>}
      {must.length > 0 && missing === 0 && (
        <Needs title="What a shop needs" needs={must} ofReseller={ofReseller} missing={0} />
      )}
      {advice.length > 0 && (
        <Needs title="Better with it" needs={advice} ofReseller={ofReseller} advice />
      )}
      <UnwelcomeList canManage={canManage} />
      {window === "looks" && (
        <Looks
          now={looks}
          busy={busy}
          failure={failed}
          onClose={() => setWindow(undefined)}
          onSave={(to) => void set({ looks: to })}
        />
      )}
      {window === "open" && (
        <Dialog
          open
          onOpenChange={(to) => !to && !busy && setWindow(undefined)}
          title={open ? "Close the shop?" : "Open the shop?"}
          description={
            open
              ? "Nobody can order any more. What was ordered goes on, and customers keep what they have."
              : "Everybody on the Internet can order then. Look every day at the orders that wait for you, and at what people report."
          }
          footer={
            <>
              <Button variant="primary" busy={busy} onClick={() => void set({ open: !open })}>
                {open ? "Close the shop" : "Open the shop"}
              </Button>
              <Button onClick={() => setWindow(undefined)} disabled={busy}>
                Cancel
              </Button>
            </>
          }
        >
          {failed && <Notice tone="danger">{failed}</Notice>}
        </Dialog>
      )}
    </div>
  );
}

/** Whether people can order, and where. */
function How({
  shop,
  open,
  missing,
  canManage,
}: {
  shop: ReadShopResponse;
  open: boolean;
  /** How many things are that nobody can do without. */
  missing: number;
  canManage: boolean;
}) {
  const at = shop.url && (
    <a
      href={shop.url}
      target="_blank"
      rel="noreferrer"
      className={`${textLink} [overflow-wrap:anywhere]`}
    >
      {shop.url}
    </a>
  );
  if (open) return <>Everybody can order{at && <> at {at}</>}.</>;
  return (
    <>
      {shop.ready
        ? "All is there that it needs."
        : `${missing === 1 ? "One thing is" : `${inWords(missing)} things are`} missing before it can open.`}
      {at && canManage && (
        <>
          {" "}
          You can try it out at {at}, and others cannot. The customer and the bill of such an order
          are real.
        </>
      )}
    </>
  );
}

const looksSay: Record<ShopLooks, { holds: string; means: string }> = {
  [ShopLooks.UNSPECIFIED]: { holds: "", means: "" },
  [ShopLooks.SIGNS]: {
    holds: "Those with something strange about them",
    means:
      "Such as an email address for a day, or a payment that Stripe finds dangerous. You get an email about each.",
  },
  [ShopLooks.ALL]: {
    holds: "All of them",
    means: "You get an email about each, and nothing is made before you accept it.",
  },
  [ShopLooks.NONE]: { holds: "None", means: "Only those wait that are on your list below." },
};

function accepted({ lookedAt, lookedAtAccepted }: ReadShopResponse): string {
  const waited = lookedAt === 1 ? "one waited" : `${lookedAt} waited`;
  const and =
    lookedAtAccepted === 0
      ? "none was"
      : lookedAtAccepted === 1
        ? "one was"
        : `${lookedAtAccepted} were`;
  return `In the last 90 days, ${waited}, and ${and} accepted.`;
}

function Looks({
  now,
  busy,
  failure,
  onClose,
  onSave,
}: {
  now: ShopLooks;
  busy: boolean;
  failure?: string;
  onClose: () => void;
  onSave: (to: ShopLooks) => void;
}) {
  const id = useId();
  const [to, setTo] = useState(now);
  return (
    <Dialog
      open
      onOpenChange={(open) => !open && !busy && onClose()}
      title="Which first orders wait for you"
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Save
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        aria-label="Which first orders wait for you"
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          onSave(to);
        }}
      >
        <ChoiceGroup<ShopLooks>
          legend="They are paid, and nothing is made until you say yes"
          name="looks"
          value={to}
          onChange={setTo}
          choices={[ShopLooks.SIGNS, ShopLooks.ALL, ShopLooks.NONE].map((value) => ({
            value,
            label: looksSay[value].holds,
            hint: looksSay[value].means,
          }))}
        />
        {failure && <Notice tone="danger">{failure}</Notice>}
      </form>
    </Dialog>
  );
}

/** What a shop needs, each with how it is and where one sees to it. */
function Needs({
  title,
  needs,
  ofReseller,
  missing = 0,
  advice = false,
}: {
  title: string;
  needs: Need[];
  ofReseller: boolean;
  missing?: number;
  /** It can open without these. */
  advice?: boolean;
}) {
  const checks = needs.flatMap((n): Check[] => {
    const about = needAbout(n, ofReseller);
    // One that this page does not know, and that is there, says nothing to anybody.
    if (!about && n.met) return [];
    return [
      {
        id: String(n.kind),
        state: n.met ? "good" : advice ? "better" : "bad",
        title: about?.label ?? n.missing,
        children: about && (n.met ? about.why : `${n.missing || about.why}`),
        action: !n.met && about && <Fix about={about} />,
      },
    ];
  });
  const list = <Checks label={title} checks={checks} />;
  return (
    <Card title={title} description={advice ? "A shop can open without these." : undefined}>
      {advice || missing > 0 ? (
        list
      ) : (
        <details>
          <summary className="cursor-pointer">All of it is there. Show it</summary>
          <div className="pt-3">{list}</div>
        </details>
      )}
    </Card>
  );
}

function Fix({ about }: { about: NonNullable<ReturnType<typeof needAbout>> }): ReactNode {
  if (!about.to) return about.fix;
  if ("section" in about.to)
    return (
      <Link
        to="/console/sales/{-$section}"
        params={{ section: about.to.section === "products" ? undefined : about.to.section }}
        className={textLink}
      >
        {about.fix}
      </Link>
    );
  return (
    <Link to={about.to.page} hash={about.to.hash} className={textLink}>
      {about.fix}
    </Link>
  );
}
