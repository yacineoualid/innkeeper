// SPDX-License-Identifier: AGPL-3.0-only

import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { Compartment, EditorState, type Extension, Prec } from "@codemirror/state";
import { EditorView, keymap } from "@codemirror/view";
import type { Role } from "@innkeeper/tokens";
import { cx } from "@innkeeper/ui";
import { tags as t } from "@lezer/highlight";
import { basicSetup } from "codemirror";
import { type RefObject, useEffect, useRef } from "react";
import type { Language } from "../../lib/files.ts";
import { useTheme } from "../../lib/theme.ts";

// CodeMirror 6 (ADR-0024, Q6), loaded only with the editor. Its colours are
// the theme's semantic roles, as CSS variables, so it follows the theme.

/** What the file editor asks of the code editor. */
export interface CodeEditorHandle {
  /** The text, with the file's own line endings. */
  text(): string;
  focus(): void;
}

// The page's own variables (tokens.css): Tailwind's --color- names exist
// only where its classes use them.
const role = (name: Role) => `var(--ik-${name})`;

const theme = EditorView.theme({
  "&": { color: role("fg"), backgroundColor: role("surface"), height: "100%" },
  "&.cm-focused": { outline: `2px solid ${role("focus")}`, outlineOffset: "-2px" },
  ".cm-scroller": {
    fontFamily: "var(--ik-font-mono, monospace)",
    fontSize: "13px",
    lineHeight: "1.5",
  },
  ".cm-content": { caretColor: role("primary") },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: role("primary") },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection":
    { backgroundColor: role("info-soft") },
  ".cm-gutters": {
    backgroundColor: role("canvas"),
    color: role("fg-muted"),
    borderRight: `1px solid ${role("line")}`,
  },
  ".cm-activeLine": { backgroundColor: "transparent" },
  ".cm-activeLineGutter": { backgroundColor: role("info-soft"), color: role("fg") },
  ".cm-specialChar": { color: role("danger-fg") },
  ".cm-searchMatch": {
    backgroundColor: role("warning-soft"),
    outline: `1px solid ${role("warning")}`,
  },
  ".cm-selectionMatch": { backgroundColor: role("info-soft") },
  "&.cm-focused .cm-matchingBracket": { backgroundColor: role("success-soft") },
  "&.cm-focused .cm-nonmatchingBracket": { backgroundColor: role("danger-soft") },
  ".cm-foldPlaceholder": {
    backgroundColor: role("canvas"),
    color: role("fg-muted"),
    border: "none",
  },
  ".cm-panels": { backgroundColor: role("raised"), color: role("fg") },
  ".cm-panels.cm-panels-top": { borderBottom: `1px solid ${role("line")}` },
  ".cm-panels.cm-panels-bottom": { borderTop: `1px solid ${role("line")}` },
  ".cm-textfield": {
    backgroundColor: role("surface"),
    color: role("fg"),
    border: `1px solid ${role("line-strong")}`,
  },
  ".cm-button": { backgroundImage: "none", backgroundColor: role("surface"), color: role("fg") },
  ".cm-tooltip": {
    backgroundColor: role("raised"),
    color: role("fg"),
    border: `1px solid ${role("line")}`,
  },
  ".cm-tooltip-autocomplete > ul > li[aria-selected]": {
    backgroundColor: role("info-soft"),
    color: role("fg"),
  },
});

const highlight = HighlightStyle.define([
  {
    tag: [t.comment, t.lineComment, t.blockComment, t.docComment],
    color: role("fg-muted"),
    fontStyle: "italic",
  },
  {
    tag: [
      t.keyword,
      t.controlKeyword,
      t.operatorKeyword,
      t.definitionKeyword,
      t.moduleKeyword,
      t.modifier,
      t.self,
    ],
    color: role("primary-fg"),
  },
  {
    tag: [t.string, t.special(t.string), t.regexp, t.character, t.attributeValue],
    color: role("success-fg"),
  },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit, t.color], color: role("info-fg") },
  { tag: [t.tagName, t.typeName, t.className, t.namespace], color: role("primary-fg") },
  {
    tag: [t.attributeName, t.propertyName, t.function(t.variableName), t.function(t.propertyName)],
    color: role("info-fg"),
  },
  {
    tag: [t.meta, t.processingInstruction, t.documentMeta, t.annotation],
    color: role("warning-fg"),
  },
  { tag: t.heading, color: role("primary-fg"), fontWeight: "600" },
  { tag: t.strong, fontWeight: "600" },
  { tag: t.emphasis, fontStyle: "italic" },
  { tag: t.link, color: role("primary-fg"), textDecoration: "underline" },
  { tag: t.invalid, color: role("danger-fg") },
]);

// Each language is its own chunk, loaded only for its files.
const languages: Record<Language, () => Promise<Extension>> = {
  php: () => import("@codemirror/lang-php").then((m) => m.php()),
  html: () => import("@codemirror/lang-html").then((m) => m.html()),
  css: () => import("@codemirror/lang-css").then((m) => m.css()),
  javascript: () => import("@codemirror/lang-javascript").then((m) => m.javascript({ jsx: true })),
  json: () => import("@codemirror/lang-json").then((m) => m.json()),
  markdown: () => import("@codemirror/lang-markdown").then((m) => m.markdown()),
  yaml: () => import("@codemirror/lang-yaml").then((m) => m.yaml()),
  xml: () => import("@codemirror/lang-xml").then((m) => m.xml()),
};

/**
 * A code editor for one file's text. It is made again when its file
 * changes; until then, the text lives in CodeMirror, read through handle.
 */
export function CodeEditor({
  initial,
  lineSeparator,
  language,
  label,
  onChange,
  onSave,
  handle,
  className = "h-[60vh] min-h-64",
}: {
  initial: string;
  lineSeparator: "\n" | "\r\n";
  language?: Language;
  /** The editor's accessible name, such as "Contents of index.php". */
  label: string;
  /** Called when the text changes. */
  onChange: () => void;
  /** Called on Ctrl-S or Cmd-S. */
  onSave: () => void;
  handle: RefObject<CodeEditorHandle | null>;
  /** Its height. */
  className?: string;
}) {
  const parent = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView>(null);
  const callbacks = useRef({ onChange, onSave });
  const dark = useRef(new Compartment());
  const syntax = useRef(new Compartment());
  const { resolved } = useTheme();

  useEffect(() => {
    callbacks.current = { onChange, onSave };
  }, [onChange, onSave]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: the theme changes through its compartment below
  useEffect(() => {
    if (!parent.current) return;
    const v = new EditorView({
      parent: parent.current,
      state: EditorState.create({
        doc: initial,
        extensions: [
          basicSetup,
          EditorState.lineSeparator.of(lineSeparator),
          syntax.current.of([]),
          syntaxHighlighting(highlight),
          theme,
          dark.current.of(EditorView.darkTheme.of(resolved === "dark")),
          EditorView.contentAttributes.of({ "aria-label": label }),
          Prec.highest(
            keymap.of([
              {
                key: "Mod-s",
                preventDefault: true,
                run: () => {
                  callbacks.current.onSave();
                  return true;
                },
              },
            ]),
          ),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) callbacks.current.onChange();
          }),
        ],
      }),
    });
    view.current = v;
    handle.current = { text: () => v.state.sliceDoc(), focus: () => v.focus() };
    // The text shows at once; its colours follow once its language loads.
    let gone = false;
    if (language) {
      void languages[language]().then(
        (ext) => {
          if (!gone) v.dispatch({ effects: syntax.current.reconfigure(ext) });
        },
        () => {
          // Without its language the text stays plain.
        },
      );
    }
    return () => {
      gone = true;
      v.destroy();
      view.current = null;
      handle.current = null;
    };
  }, [initial, lineSeparator, language, label, handle]);

  useEffect(() => {
    view.current?.dispatch({
      effects: dark.current.reconfigure(EditorView.darkTheme.of(resolved === "dark")),
    });
  }, [resolved]);

  return (
    <div
      ref={parent}
      className={cx("overflow-hidden rounded-md border border-line-strong", className)}
    />
  );
}
