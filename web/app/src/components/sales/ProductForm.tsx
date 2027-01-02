// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  LimitKind,
  PlanService,
  type Product,
  ProductDetailsSchema,
  ProductKind,
  ProductService,
  ResellerService,
  SellerService,
  Shelf,
} from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { languageName } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { otherLanguages } from "../../lib/languages.ts";
import { describePlan, type PlanDraft, planDraft } from "../../lib/plans.ts";
import { describeResellerPlan } from "../../lib/resellers.ts";
import {
  extraKinds,
  extrasOf,
  type PriceDraft,
  pricesOf,
  productKinds,
  shelves,
} from "../../lib/sales.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { PriceFields } from "./PriceFields.tsx";

/** What of a product one changes: what people read, or what is in it. The rest of it stays. */
export type ProductPart = "words" | "inside";

/** A form that makes a product with its prices, or changes a part of one. */
export function ProductForm({
  product,
  part,
  language,
  onDone,
  onCancel,
}: {
  /** The product to change; undefined for a new one. */
  product?: Product;
  part?: ProductPart;
  /** The language in which it is described first. */
  language: string;
  /** It is there, or changed: with the ID of a new one. */
  onDone: (id: string) => Promise<unknown>;
  onCancel?: () => void;
}) {
  const client = createClient(ProductService, useTransport());
  const plans = useQuery(PlanService.method.listPlans);
  const currencies = useQuery(SellerService.method.listCurrencies).data?.currencies ?? [];
  const usual = useQuery(SellerService.method.readSeller).data?.seller?.currency ?? "";
  const [kind, setKind] = useState(product?.kind ?? ProductKind.HOSTING);
  const [name, setName] = useState(product?.name ?? "");
  const [description, setDescription] = useState(product?.description ?? "");
  const [shelf, setShelf] = useState(product?.shelf ?? Shelf.PREPARING);
  const [planId, setPlanId] = useState(product?.planId ?? "");
  const [resellerPlanId, setResellerPlanId] = useState(product?.resellerPlanId ?? "");
  const [extras, setExtras] = useState<PlanDraft>(() => planDraft(product?.extras ?? []));
  const [byHand, setByHand] = useState(product?.byHand ?? true);
  const [words, setWords] = useState<WordsDraft>(() =>
    Object.fromEntries((product?.words ?? []).map((w) => [w.language, w])),
  );
  const [prices, setPrices] = useState<PriceDraft[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const plan = plans.data?.plans.find((p) => p.id === planId);
  // Resellers sell no reselling.
  const { staff } = useSide();
  const resellers = useInstallation().data?.features.includes(Feature.Resellers) ?? false;
  const offersReselling = (staff && resellers) || kind === ProductKind.RESELLING;
  const forResellers = useQuery(ResellerService.method.listResellerPlans, undefined, {
    enabled: kind === ProductKind.RESELLING,
  }).data?.plans;
  const resellerPlan = forResellers?.find((p) => p.id === resellerPlanId);
  const readable = part !== "inside";
  const inside = part !== "words";

  async function save(event: FormEvent) {
    event.preventDefault();
    const more = kind === ProductKind.EXTRA ? extrasOf(extras) : { extras: [] };
    if ("error" in more) return setError(more.error);
    const inOthers = otherLanguages(language).flatMap(({ code }) => {
      const w = words[code];
      return w?.name.trim() || w?.description.trim() ? [{ language: code, ...w }] : [];
    });
    const offered = pricesOf(prices, currencies);
    if ("error" in offered) return setError(offered.error);
    const details = create(ProductDetailsSchema, {
      name,
      description,
      shelf,
      planId: kind === ProductKind.HOSTING ? planId : "",
      resellerPlanId: kind === ProductKind.RESELLING ? resellerPlanId : "",
      extras: more.extras,
      byHand: kind === ProductKind.OTHER && byHand,
      words: inOthers.map(({ language, name, description }) => ({ language, name, description })),
    });
    setBusy(true);
    setError(undefined);
    try {
      const saved = product
        ? await client.updateProduct({ id: product.id, details })
        : await client.createProduct({ kind, details, prices: offered.prices });
      await onDone(saved.product?.id ?? "");
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={product ? `Change ${product.name}` : "New product"}
      className="flex flex-col gap-5"
    >
      {!product && (
        <ChoiceGroup
          legend="What it is"
          name="kind"
          layout="grid"
          choices={productKinds.filter((k) => k.value !== ProductKind.RESELLING || offersReselling)}
          value={kind}
          onChange={setKind}
        />
      )}
      <div className="grid items-start gap-3 sm:grid-cols-2">
        {readable && (
          <Field
            label="Name"
            hint="It will be on the invoice."
            required
            maxLength={80}
            autoComplete="off"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        )}
        {inside && kind === ProductKind.HOSTING && (
          <SelectField
            label="Plan"
            hint={plan ? describePlan(plan) : "What the project that comes with it may have."}
            value={planId}
            onChange={(e) => setPlanId(e.target.value)}
          >
            <option value="" disabled>
              Choose…
            </option>
            {plans.data?.plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
        )}
        {inside && kind === ProductKind.RESELLING && (
          <SelectField
            label="Plan for resellers"
            hint={
              resellerPlan
                ? describeResellerPlan(resellerPlan)
                : "How much whoever has it may have."
            }
            value={resellerPlanId}
            onChange={(e) => setResellerPlanId(e.target.value)}
          >
            <option value="" disabled>
              Choose…
            </option>
            {forResellers?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
        )}
      </div>
      {inside && kind === ProductKind.RESELLING && forResellers?.length === 0 && (
        <Notice tone="info">
          There are no plans for resellers yet.{" "}
          <Link to="/console/resellers" className="font-medium underline">
            Make one first
          </Link>
          .
        </Notice>
      )}
      {inside && kind === ProductKind.HOSTING && plans.data?.plans.length === 0 && (
        <Notice tone="info">
          There are no plans yet.{" "}
          <Link to="/console/plans" className="font-medium underline">
            Make one first
          </Link>
          .
        </Notice>
      )}
      {inside && kind === ProductKind.OTHER && (
        <Checkbox
          label="People do this, and not a program"
          hint="Such as moving a site by hand. The tax office tells the two apart."
          checked={byHand}
          onChange={(e) => setByHand(e.target.checked)}
        />
      )}
      {inside && kind === ProductKind.EXTRA && <ExtraFields draft={extras} onChange={setExtras} />}
      {readable && (
        <>
          <TextArea
            label="Description"
            hint="For those who buy it. May be empty."
            rows={3}
            maxLength={2000}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
          {otherLanguages(language).map(({ code }) => (
            <WordsFields
              key={code}
              language={code}
              usual={language}
              words={words[code]}
              onChange={(w) => setWords({ ...words, [code]: w })}
            />
          ))}
        </>
      )}
      {!product && (
        <PriceFields currencies={currencies} usual={usual} drafts={prices} onChange={setPrices} />
      )}
      {!part && (
        <ChoiceGroup
          legend="Who can get it"
          name="shelf"
          layout="grid"
          choices={shelves}
          value={shelf}
          onChange={setShelf}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {product ? "Save product" : "Add product"}
        </Button>
        {onCancel && (
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        )}
      </div>
    </form>
  );
}

type Words = { name: string; description: string };
type WordsDraft = Record<string, Words | undefined>;

/** What a product is called and says in another language. */
function WordsFields({
  language,
  usual,
  words = { name: "", description: "" },
  onChange,
}: {
  language: string;
  usual: string;
  words?: Words;
  onChange: (words: Words) => void;
}) {
  const into = languageName(language);
  // It stays as it was at first: it does not close under somebody's hands.
  const [open] = useState(words.name !== "");
  return (
    <details open={open}>
      <summary className="cursor-pointer text-sm font-medium">In {into}, too</summary>
      <div className="mt-3 flex flex-col gap-3">
        <p className="text-sm text-fg-muted">
          For customers who read {into}: on their bills, in emails, and in the shop. Without it,
          they read the {languageName(usual)} one.
        </p>
        <Field
          label={`Name in ${into}`}
          maxLength={80}
          lang={language}
          autoComplete="off"
          value={words.name}
          onChange={(e) => onChange({ ...words, name: e.target.value })}
        />
        <TextArea
          label={`Description in ${into}`}
          rows={3}
          maxLength={2000}
          lang={language}
          value={words.description}
          onChange={(e) => onChange({ ...words, description: e.target.value })}
        />
      </div>
    </details>
  );
}

/** Of what an extra gives more, and how much: some fields to begin with, and any other. */
function ExtraFields({
  draft,
  onChange,
}: {
  draft: PlanDraft;
  onChange: (draft: PlanDraft) => void;
}) {
  const usual = [LimitKind.DISK_SPACE, LimitKind.MAILBOXES];
  const shown = extraKinds.filter((k) => usual.includes(k.kind) || draft[k.kind] !== undefined);
  const others = extraKinds.filter((k) => !shown.includes(k));
  return (
    <fieldset>
      <legend className="mb-2 text-sm font-medium">How much more there is</legend>
      <div className="grid items-start gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {shown.map((info) => (
          <Field
            key={info.kind}
            label={info.label}
            type="number"
            inputMode={info.fractions ? "decimal" : "numeric"}
            step={info.fractions ? "any" : 1}
            min={0}
            max={info.max}
            value={draft[info.kind] ?? ""}
            onChange={(e) => onChange({ ...draft, [info.kind]: e.target.value })}
          />
        ))}
        <SelectField
          label="Of something else"
          value=""
          onChange={(e) => onChange({ ...draft, [Number(e.target.value)]: "" })}
        >
          <option value="" disabled>
            Choose…
          </option>
          {others.map((info) => (
            <option key={info.kind} value={info.kind}>
              {info.label}
            </option>
          ))}
        </SelectField>
      </div>
    </fieldset>
  );
}
