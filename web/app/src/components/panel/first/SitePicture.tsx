// SPDX-License-Identifier: AGPL-3.0-only

import type { Site } from "@innkeeper/api";
import { DarkDoor, useWidth } from "@innkeeper/ui";
import { isVisible, type SiteHow, type SiteStatus } from "../../../lib/glance.ts";

/** The frame is as wide as a computer's screen, and then made smaller: so a site looks as it does there. */
const screen = 1280;
/** How a site is that has nothing wrong with it. */
const fine: SiteHow[] = ["up", "ready", "starting", "waits"];
/** How high a picture is beside its width. */
const shape = 0.49;

/**
 * A site as it looks, small (ADR-0079). The browser draws it itself, in a frame of the panel in which it is locked:
 * nothing of it runs, and nobody can click on it. The site's name and what leads to it stand beside it, so it is
 * decoration. A site that nobody can get to now is a door without a light.
 */
export function SitePicture({
  site,
  is,
  tall = false,
}: {
  site: Site;
  is: SiteStatus;
  /** As high as what it is in, and not lower than its shape. */
  tall?: boolean;
}) {
  const [box, width] = useWidth(380);
  return (
    <div
      ref={box}
      className={`relative w-full shrink-0 overflow-hidden bg-track ${tall ? "min-h-full" : ""}`}
      style={{ aspectRatio: `1 / ${shape}` }}
    >
      {isVisible(site) ? (
        <iframe
          src={`/picture/${encodeURIComponent(site.id)}`}
          title={`How ${site.name} looks`}
          sandbox=""
          loading="lazy"
          tabIndex={-1}
          aria-hidden
          className="pointer-events-none absolute top-0 left-0 origin-top-left border-0"
          style={{
            width: screen,
            height: `${(100 * screen) / width}%`,
            transform: `scale(${width / screen})`,
          }}
        />
      ) : fine.includes(is.how) ? (
        // Its server has not looked at it yet.
        <div
          aria-hidden
          className="grid size-full place-items-center text-7xl font-semibold text-white"
          style={{ backgroundColor: site.color || undefined }}
        >
          {site.name.slice(0, 1).toUpperCase()}
        </div>
      ) : (
        <DarkDoor label={`${site.name}: ${is.label.toLowerCase()}`} />
      )}
    </div>
  );
}

/** The first letter of a site's name, on its colour: to know it by in a list. */
export function SiteLetter({ site }: { site: Site }) {
  return (
    <span
      aria-hidden
      className="grid size-10 shrink-0 place-items-center rounded-lg font-semibold text-white"
      // The site's own colour, on which white can be read: the control plane sees to that.
      style={{ backgroundColor: site.color || undefined }}
    >
      {site.name.slice(0, 1).toUpperCase()}
    </span>
  );
}
