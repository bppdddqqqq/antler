// Where the review routine keeps its files. Pure string builders: the marker
// sits at the root, everything else under `<org>/`.

// `org`, `repo` and `id` come from server JSON, so each becomes one encoded
// path segment (a GitLab `group/sub` stays one), and a segment that would
// climb or vanish is refused rather than followed.
function seg(value: string): string {
  const e = encodeURIComponent(value)
  if (e === '' || e === '.' || e === '..') throw new Error(`not usable as a path segment: ${JSON.stringify(value)}`)
  return e
}

export function reviewRoot(home: string): string {
  return `${home}/.local/state/antler/review`
}
export function markerPath(root: string): string {
  return `${root}/orchestrator.json`
}
export function orgDir(root: string, org: string): string {
  return `${root}/${seg(org)}`
}
export function statePath(root: string, org: string): string {
  return `${orgDir(root, org)}/state.json`
}
export function prDir(root: string, org: string, repo: string, id: string): string {
  return `${orgDir(root, org)}/prs/${seg(repo)}-${seg(id)}`
}
export function roundDir(root: string, org: string, repo: string, id: string, round: number): string {
  if (!Number.isSafeInteger(round) || round < 0) throw new Error(`not a round number: ${round}`)
  return `${prDir(root, org, repo, id)}/round-${round}`
}
// What goes back to the reviewer, and the steps of a send to make again: each
// in the round whose chain they came from.
export function reworkPath(root: string, org: string, repo: string, id: string, round: number): string {
  return `${roundDir(root, org, repo, id, round)}/rework.json`
}
export function retryPath(root: string, org: string, repo: string, id: string, round: number): string {
  return `${roundDir(root, org, repo, id, round)}/retry.json`
}
export function historyPath(root: string, org: string, repo: string, id: string): string {
  return `${prDir(root, org, repo, id)}/history.jsonl`
}
export function sharedDir(root: string, org: string): string {
  return `${orgDir(root, org)}/shared`
}
export function notesPath(root: string, org: string, repo: string, id: string): string {
  return `${sharedDir(root, org)}/notes/${seg(repo)}-${seg(id)}.md`
}
export function overlapPath(root: string, org: string): string {
  return `${sharedDir(root, org)}/overlap.json`
}
export function logPath(root: string, org: string): string {
  return `${orgDir(root, org)}/logs/review.log`
}
