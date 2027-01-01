// SPDX-License-Identifier: Apache-2.0

// The Innkeeper design system (ADR-0016). Components use the semantic colour
// roles from @innkeeper/tokens; apps add this package's sources to Tailwind
// with @source.

export { Aside } from "./Aside.tsx";
export {
  Button,
  type ButtonSize,
  type ButtonVariant,
  buttonClasses,
  PrimaryButton,
} from "./Button.tsx";
export {
  type ChartColumn,
  type ChartPoint,
  type ChartSeries,
  ColumnChart,
  LineChart,
  useWidth,
} from "./Chart.tsx";
export { cx } from "./cx.ts";
export { type DayChoice, Days } from "./Days.tsx";
export { Dialog, DialogClose } from "./Dialog.tsx";
export { Badge, EmptyState, Notice, Skeleton, SkeletonText, Spinner } from "./Feedback.tsx";
export { Finder, FinderField, type FinderGroup, type FinderItem } from "./Finder.tsx";
export {
  Checkbox,
  type Choice,
  ChoiceGroup,
  Field,
  SegmentedControl,
  SelectField,
  Switch,
  TextArea,
} from "./Form.tsx";
export {
  type Bar,
  Bars,
  DarkDoor,
  LastRuns,
  type Night,
  Nights,
  type Ran,
  Setting,
  Settings,
  settingClasses,
  Trend,
  tileClasses,
} from "./Glance.tsx";
export { CopyButton, ShownOnce } from "./HandOn.tsx";
export { Heading, Under } from "./Heading.tsx";
export { Kept } from "./Kept.tsx";
export { Card, Meter } from "./Layout.tsx";
export {
  DropZone,
  LitDoor,
  lampButton,
  OnLamp,
  Progress,
  type Step,
  type StepState,
  Steps,
} from "./Making.tsx";
export {
  Menu,
  MenuItem,
  MenuLabel,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
} from "./Menu.tsx";
export {
  BigNumber,
  Door,
  initials,
  type Need,
  NeedsLater,
  NeedsYou,
  NothingNeeded,
  needButton,
  PageHead,
} from "./Page.tsx";
export { PaperSheet } from "./PaperSheet.tsx";
export { QrCode } from "./QrCode.tsx";
export { Rule, Rules } from "./Rules.tsx";
export { type Share, Shares } from "./Shares.tsx";
export { Sheet } from "./Sheet.tsx";
export { type Tallied, Tally } from "./Tally.tsx";
export {
  type Check,
  type CheckState,
  Checks,
  Columns,
  Facts,
  More,
  moreRow,
  Thing,
  Things,
  textLink,
  thingLink,
  Used,
} from "./Things.tsx";
export { Timeline, type TimelineStep } from "./Timeline.tsx";
export type { BadgeTone, Tone } from "./tone.ts";
