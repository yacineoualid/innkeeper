// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { BackupService, BackupTarget, type Setup } from "@innkeeper/api";
import { Notice, Rule } from "@innkeeper/ui";
import { describeRetention, placeAdvice } from "../../../lib/backups.ts";
import { placeSays, settingNames } from "../../../lib/settings.ts";
import { KeepFields, PlaceFields } from "../Fields.tsx";
import { Change } from "./Change.tsx";

/** Whether backups go anywhere. */
export const isPlace = (t: BackupTarget | undefined) =>
  t === BackupTarget.LOCAL || t === BackupTarget.S3;

/** Where backups go, and what that place does not protect from. */
export function Place({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const there = isPlace(setup.answers?.backups?.target);
  const { data } = useQuery(BackupService.method.getBackupPlace, {}, { enabled: there });
  const advice = data?.place ? placeAdvice(data.place) : [];
  const [name] = settingNames.place;
  return (
    <Rule
      name={name}
      holds={placeSays(setup.answers)}
      action={
        canManage && (
          <Change
            setup={setup}
            name={name}
            label={there ? "Change…" : "Choose a place…"}
            description="Every project is backed up each night, encrypted. When you save, the server tries the place with a small file."
          >
            {(f) => <PlaceFields {...f} />}
          </Change>
        )
      }
      below={
        advice.length > 0 && (
          <div className="flex flex-col gap-3">
            {advice.map((text) => (
              <Notice key={text} tone="warning">
                {text}
              </Notice>
            ))}
          </div>
        )
      }
    >
      {there
        ? "Every project, each night, encrypted. The place was tried with a small file."
        : "A failed disk or a mistake can lose every site for good."}
    </Rule>
  );
}

/** How long backups stay there. */
export function Keep({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const b = setup.answers?.backups;
  const [name] = settingNames.keep;
  return (
    <Rule
      name={name}
      holds={describeRetention(b?.keep)}
      action={
        canManage && (
          <Change setup={setup} name={name}>
            {(f) => <KeepFields {...f} />}
          </Change>
        )
      }
    >
      What does not change is stored once, so older backups cost little.
    </Rule>
  );
}
