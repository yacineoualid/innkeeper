// SPDX-License-Identifier: Apache-2.0

/** The colour tones of badges, notices and meters. */
export type Tone = "neutral" | "info" | "success" | "warning" | "danger";

/** Those of a badge: "lamp" is for what waits for a person, and only for that (ADR-0074). */
export type BadgeTone = Tone | "lamp";
