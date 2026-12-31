// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Dialog, DialogClose } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { cleanName, fullName, readData, writeData, type ZoneRecord } from "../../lib/zones.ts";
import { isMissing, newDraft, type RecordDraft, RecordFields } from "./RecordFields.tsx";

/** A form for a new record, or for one that is there. */
export function RecordForm({
  domain,
  record,
  onDone,
  onRemove,
  onClose,
}: {
  domain: string;
  /** The record to change; undefined for a new one. */
  record?: ZoneRecord;
  onDone: (r: ZoneRecord) => void;
  /** Takes the record away, for whoever opened it from where there is no other button for that. */
  onRemove?: () => void;
  onClose: () => void;
}) {
  const formId = useId();
  const [draft, setDraft] = useState<RecordDraft>(() =>
    record
      ? {
          name: record.name === "@" ? "" : record.name,
          type: record.type,
          ttl: record.ttl,
          fields: readData(record.type, record.data),
        }
      : newDraft(),
  );
  const [missing, setMissing] = useState(false);

  function done(event: FormEvent) {
    event.preventDefault();
    // Not for the form around the dialog in the page's tree.
    event.stopPropagation();
    if (isMissing(draft)) return setMissing(true);
    const { name, type, ttl, fields } = draft;
    onDone({ name: cleanName(domain, name), type, ttl, data: writeData(type, fields) });
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={record ? "Change a record" : "Add a record"}
      footer={
        <>
          {onRemove && (
            <Button className="me-auto" onClick={onRemove}>
              Take it away
            </Button>
          )}
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button type="submit" form={formId} variant="primary">
            {record ? "Change" : "Add"}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={done} noValidate className="flex flex-col gap-3">
        <RecordFields
          draft={draft}
          onChange={(next) => {
            if (next.type !== draft.type) setMissing(false);
            setDraft(next);
          }}
          missing={missing}
          nameHint={(name) =>
            `The record is for ${fullName(domain, cleanName(domain, name))}. Leave it empty for ${domain} itself.`
          }
        />
      </form>
    </Dialog>
  );
}
