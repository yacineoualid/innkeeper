// SPDX-License-Identifier: AGPL-3.0-only

/** The time zones the browser knows, for the time zone field. */
export function TimeZones() {
  const zones =
    typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  return (
    <datalist id="ik-time-zones">
      {zones.map((z) => (
        <option key={z} value={z} />
      ))}
    </datalist>
  );
}
