// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Brand, BrandService, type Colors, type Picture, PictureKind } from "@innkeeper/api";
import { Button, Checkbox, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useId, useRef, useState } from "react";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { useSide } from "../../lib/side.tsx";

const usual = "#76232F";
const isColour = (s: string) => /^#?[0-9a-f]{6}$/i.test(s.trim());

/** The colour, the logo and the icon of a brand. */
export function BrandLook({
  brand,
  onChange,
  onClose,
}: {
  brand: Brand;
  onChange: () => Promise<void>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const face = brand.face;
  const [color, setColor] = useState(face?.color ?? "");
  const [says, setSays] = useState(face?.saysInnkeeper ?? true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const called = brand.name || "your own";
  const picker = useId();

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(BrandService, transport).setLook({
        id: brand.id,
        color,
        saysInnkeeper: says,
      });
      await onChange();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <form
        onSubmit={save}
        aria-label={`Colour of ${called}`}
        noValidate
        className="flex flex-col gap-4"
      >
        <div className="flex items-start gap-3">
          <Field
            label="Colour"
            hint="The one that people know you by, such as that of your logo. Everything else follows from it. Empty for ours."
            placeholder="#1A5FB4"
            autoComplete="off"
            spellCheck={false}
            value={color}
            onChange={(e) => setColor(e.target.value)}
            className="flex-1"
          />
          <label htmlFor={picker} className="sr-only">
            Choose the colour
          </label>
          <input
            id={picker}
            type="color"
            value={
              isColour(color)
                ? `#${color.trim().replace("#", "").toLowerCase()}`
                : usual.toLowerCase()
            }
            onChange={(e) => setColor(e.target.value.toUpperCase())}
            className="mt-6.5 h-10 w-14 cursor-pointer rounded-md border border-line-strong bg-surface p-1"
          />
        </div>
        <Preview color={color} />
        <Checkbox
          label="Say at the foot of the pages that they run on Innkeeper"
          hint="A line with a link to the source code. If you have changed the program, its licence wants you to offer your source to those who use it here."
          checked={says}
          onChange={(e) => setSays(e.target.checked)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" busy={busy}>
            Save the colour
          </Button>
          <Button disabled={busy} onClick={onClose}>
            Close
          </Button>
        </div>
      </form>
      <div className="flex flex-col gap-5 border-t border-line pt-5">
        <OnePicture
          brand={brand}
          kind={PictureKind.LOGO}
          label="Logo"
          hint="PNG or JPEG, at most 1 MB. It is shown 36 pixels high: a wide one of at least 110 pixels is sharp on every screen."
          picture={face?.logo}
          onChange={onChange}
        />
        <OnePicture
          brand={brand}
          kind={PictureKind.LOGO_DARK}
          label="Logo for a dark ground"
          hint="For those whose screens are dark. Without one, the other is taken."
          picture={face?.logoDark}
          dark
          onChange={onChange}
        />
        <OnePicture
          brand={brand}
          kind={PictureKind.ICON}
          label="Icon"
          hint="A square of at least 48 pixels, for the tab of the browser. Without one, it is the first letter of the name."
          picture={face?.icon}
          onChange={onChange}
        />
      </div>
    </div>
  );
}

const grounds = {
  light: ["#FAF6EF", "#FFFFFF", "#2D2926"],
  dark: ["#2D2926", "#36322E", "#FAF6EF"],
};

/** What would be made of a colour, on a light ground and on a dark one. */
function Preview({ color }: { color: string }) {
  const asked = useDebounced(isColour(color) ? color.trim() : "", 200);
  const { resellerId } = useSide();
  const { data, error } = useQuery(
    BrandService.method.tryColor,
    { color: asked, resellerId },
    { enabled: asked !== "" },
  );
  if (asked === "") return null;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  return (
    <div className="flex flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Sample title="On a light ground" ground={grounds.light} colors={data.light} />
        <Sample title="On a dark ground" ground={grounds.dark} colors={data.dark} />
      </div>
      {data.light?.primary !== data.color && (
        <p className="text-sm text-fg-muted">
          On a light ground, the colour itself would be hard to read, so it is a little darker
          there.
        </p>
      )}
      {data.nearDanger && (
        <Notice tone="warning">
          This is close to the red of buttons that delete something. People tell them apart by their
          words alone then.
        </Notice>
      )}
    </div>
  );
}

function Sample({
  title,
  ground: [canvas, surface, ink],
  colors: c,
}: {
  title: string;
  ground: string[];
  colors?: Colors;
}) {
  if (!c) return null;
  return (
    <figure className="flex flex-col gap-1.5">
      <figcaption className="text-sm font-medium">{title}</figcaption>
      <div
        aria-hidden
        className="flex flex-col gap-3 rounded-lg border border-line p-4 text-sm"
        style={{ background: canvas, color: ink }}
      >
        <div
          className="flex flex-wrap items-center gap-3 rounded-md p-3"
          style={{ background: surface }}
        >
          <span
            className="rounded-md px-3 py-1.5 font-medium"
            style={{ background: c.primary, color: c.onPrimary }}
          >
            Save
          </span>
          <span
            className="rounded-md px-3 py-1.5 font-medium"
            style={{ background: c.primaryHover, color: c.onPrimary }}
          >
            Save
          </span>
          <span
            className="font-medium underline underline-offset-4"
            style={{ color: c.primaryText }}
          >
            A link
          </span>
          <span
            className="rounded-full px-1.5 text-xs font-medium"
            style={{ background: c.accent, color: c.onAccent }}
          >
            3
          </span>
        </div>
      </div>
    </figure>
  );
}

function OnePicture({
  brand,
  kind,
  label,
  hint,
  picture,
  dark = false,
  onChange,
}: {
  brand: Brand;
  kind: PictureKind;
  label: string;
  hint: string;
  picture?: Picture;
  dark?: boolean;
  onChange: () => Promise<void>;
}) {
  const transport = useTransport();
  const input = useRef<HTMLInputElement>(null);
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function set(content: Uint8Array<ArrayBuffer>) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(BrandService, transport).setPicture({ id: brand.id, kind, content });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <p id={`${id}-hint`} className="text-sm text-fg-muted">
        {hint}
      </p>
      {picture && (
        <div className="flex flex-wrap items-center gap-4">
          <span
            className="rounded-md border border-line p-3"
            style={{ background: dark ? grounds.dark[1] : grounds.light[1] }}
          >
            <img
              src={picture.url}
              alt={`${label} of ${brand.name || "your own"}`}
              width={picture.width}
              height={picture.height}
              className="h-9 w-auto max-w-60 object-contain"
            />
          </span>
          <Button size="sm" busy={busy} onClick={() => void set(new Uint8Array())}>
            Take it away
          </Button>
        </div>
      )}
      <input
        ref={input}
        id={id}
        type="file"
        accept="image/png,image/jpeg"
        aria-describedby={`${id}-hint`}
        disabled={busy}
        onChange={async (e) => {
          const file = e.target.files?.[0];
          if (!file) return;
          if (file.size > 1 << 20) {
            setError("This picture is too large: 1 MB is the most.");
            e.target.value = "";
            return;
          }
          await set(new Uint8Array(await file.arrayBuffer()));
        }}
        className="text-sm file:me-3 file:cursor-pointer file:rounded-md file:border file:border-line-strong file:bg-surface file:px-3 file:py-1.5 file:font-medium file:text-fg"
      />
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
