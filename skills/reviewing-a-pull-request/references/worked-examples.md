# Worked examples

## A finding, before and after

The same finding on a real pull request. Before — 95 words, as actually posted:

> **1. `handleRowClick` resolves a job definition by name, and can silently fail.** It calls
> `queryJobSchedules({ jobName: title, limit: 200 })` and then finds by `jobDefinitionId`. Per
> `QueryJobSchedulesRequest`, `jobName` is a "starts with or contains" filter, not an exact
> match, so with more than 200 partial matches the target falls outside the page and the click
> does nothing. A run whose definition has no schedule at all resolves nothing either. Worth
> checking whether `getJobRunById` already returns the `nodeId` this lookup exists solely to
> obtain — if it does, the second request can go entirely.

After — 42 words, split into the finding and the question it was hiding:

> 🚫[blocker] **`handleRowClick` can no-op silently**
> `jobName` is contains/starts-with, not exact — past `limit: 200` the target falls off the page; a run with no schedule resolves nothing either.
> Both land in `catch {}`. Log it and toast it.

> ❔[question] **Does `getJobRunById` already return `nodeId`?**
> If so the schedule query goes entirely.

Cut: the sentence restating the call the author wrote, the citation of the request type, the
hedge ("Worth checking whether…"). Kept: trigger, outcome, fix.

## A whole review at the target shape

Six findings, 7-line summary.

```
3 🚫 / 2 ⚠️ / 1 ❔ — the row click resolves a job by name-matching schedules, so a run with no schedule never opens.
• Job-details nodeId resolved by name-matching schedules — 🚫 useJobResultsGrid.ts:286,303
• Anchor to nowhere for an in-app action — 🚫 jobResults.columns.tsx:144
• Operator-label precedence inverted — 🚫 FilterRow.tsx:59
• Row click dies silently on a missing jobRunId — ⚠️ useJobResultsGrid.ts:265
• No test covers the terminal-name mapping or the row click — ⚠️ (no inline home)
• Terminal sort dropped — ❔ useJobResultsGrid.ts:29
```

`useJobResultsGrid.ts:286` —

> 🚫[blocker] **Job-details `nodeId` resolved by name-matching schedules**
> An on-demand run has no schedule, and `jobName` is contains/starts-with over the server's default 50-row page,
> so a name that is a substring of others falls off it — both end at the `open_error` toast with
> no tab. Fall back to `JOB_RESULTS_NODE_ID` when nothing matches, as `LeftPanelAutomationJobs.tsx:118`
> already does, and send an explicit `limit`. (`:303`)

`useJobResultsGrid.ts:265` —

> ⚠️[important] **Row click dies silently on a missing `jobRunId`**
> A row with no `jobRunId`, or a blank `jobName`, returns before either request — no toast,
> no log. Toast `open_error` here too.

`jobResults.columns.tsx:144` —

> 🚫[blocker] **`href="#"` is an anchor to nowhere**
> Ctrl- or middle-clicking a terminal opens a
> blank tab instead of the terminal. No other `Link` in the repo takes `onClick`; render a
> button carrying `ROW_SECONDARY_ACTION_PROP` instead.

`useJobResultsGrid.ts:29` —

> ❔[question] **Terminal sort dropped on purpose?**
> If not, restore it here and at `jobResults.columns.tsx:128`; the description doesn't mention it.

## Tag instability — why the outcome must be written

Two independent reviews of the same operator-label bug tagged it 🚫 and then ❕. The one that
demoted it had described the code — "overridden without a trace" — while the one that blocked
described the outcome: "the size filter reads `<` instead of *is less than*". Same defect,
same file. Write the outcome and the tag stops moving.
