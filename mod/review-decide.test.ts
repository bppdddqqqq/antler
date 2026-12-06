import { describe, expect, test } from 'claude-code/testing'

import { decideMode, newRepliesInMyThreads, threadList, waitingCandidates } from './review/decide'
import type { PrEntry } from './review/store'

const entry = (o: Partial<PrEntry> = {}): PrEntry => ({ repo: 'r', id: '1', round: 1, failures: 0, reworks: 0, retries: 0, ...o })
const chain = (status: 'waiting' | 'decided', head: string) => ({ itemId: 1, session: 's', status, head, round: 1 })

describe('decideMode', () => {
  test('no entry is a full review', () => {
    expect(decideMode(undefined, 'h', {})).toEqual({ mode: 'full' })
  })
  test('an earlier failure with no decided head retries in full', () => {
    expect(decideMode(entry({ failures: 1, failedHead: 'h' }), 'h', {})).toEqual({ mode: 'full' })
  })
  test('a new head whose decided head is its ancestor is a delta', () => {
    expect(decideMode(entry({ decidedHead: 'a' }), 'b', { ancestor: true })).toEqual({ mode: 'delta', prevHead: 'a' })
  })
  test('a new head over rewritten history is full', () => {
    expect(decideMode(entry({ decidedHead: 'a' }), 'b', { ancestor: false })).toEqual({ mode: 'full' })
  })
  test('the same head with a chain waiting is skipped', () => {
    const p = decideMode(entry({ decidedHead: 'a', chain: chain('waiting', 'a') }), 'a', {})
    expect('skip' in p).toBe(true)
  })
  test('the same head with rework pending is skipped', () => {
    const p = decideMode(entry({ decidedHead: 'a' }), 'a', { reworkPending: true, newReplies: true })
    expect('skip' in p).toBe(true)
  })
  test('a dismissed head is skipped until a new reply', () => {
    expect('skip' in decideMode(entry({ decidedHead: 'a', dismissedHead: 'a' }), 'a', { newReplies: false })).toBe(true)
    expect(decideMode(entry({ decidedHead: 'a', dismissedHead: 'a' }), 'a', { newReplies: true })).toEqual({ mode: 'replies' })
  })
  test('a dismissed head with a new push reviews again', () => {
    expect(decideMode(entry({ decidedHead: 'a', dismissedHead: 'a' }), 'b', { ancestor: true })).toEqual({ mode: 'delta', prevHead: 'a' })
  })
  test('a decided head with a new reply is replies, without one is skipped', () => {
    expect(decideMode(entry({ decidedHead: 'a' }), 'a', { newReplies: true })).toEqual({ mode: 'replies' })
    expect('skip' in decideMode(entry({ decidedHead: 'a' }), 'a', { newReplies: false })).toBe(true)
  })
  test('two failures on the same head skip, and say so', () => {
    expect(decideMode(entry({ failures: 2, failedHead: 'a' }), 'a', {})).toEqual({ skip: 'failed twice' })
  })
  test('two failures on an older head do not block a new head', () => {
    expect(decideMode(entry({ failures: 2, failedHead: 'a' }), 'b', {})).toEqual({ mode: 'full' })
  })
  test('two rework rounds on the same head skip, and say so', () => {
    expect(decideMode(entry({ decidedHead: 'a', reworks: 2, reworkHead: 'a' }), 'a', { newReplies: true })).toEqual({ skip: 'rework limit' })
  })
  test('two rework rounds do not block a new head', () => {
    expect(decideMode(entry({ decidedHead: 'a', reworks: 2, reworkHead: 'a' }), 'b', { ancestor: true })).toEqual({ mode: 'delta', prevHead: 'a' })
  })
  test('a rework count with no head is not a limit', () => {
    expect(decideMode(entry({ decidedHead: 'a', reworks: 2 }), 'a', { newReplies: true })).toEqual({ mode: 'replies' })
  })
  test('a withdrawn round is full, never a delta from the withdrawn head', () => {
    expect(decideMode(entry({ round: 2, chain: undefined }), 'b', { ancestor: true })).toEqual({ mode: 'full' })
  })
})

const row = (key: string, on: string, quietMs: number, sinceMs: number, extra: object = {}) => ({
  key, title: key, detail: '', waiting: { on, quietMs, since: new Date(sinceMs).toISOString() }, ...extra,
})

describe('waitingCandidates', () => {
  const status = [
    { title: 'my open pull requests', rows: [row('s:pr:P/r#9', 'me', 99, 1)] },
    {
      title: 'reviews waiting on me',
      rows: [
        row('s:pr:P/r#3', 'me', 100, 30),
        row('s:pr:P/r#1', 'me', 100, 10, { title: 'one' }),
        row('s:pr:P/r#4', 'me', 100, 5, { draft: true }),
        row('s:pr:P/r#5', 'them', 100, 5),
        row('s:pr:P/r#6', 'me', 10, 5),
        row('s:pr:P/r#7', 'me', 50, 20),
        { key: 's:pr:P/r#8', title: 'no wait' },
        row('s:issue:K-1', 'me', 100, 1),
      ],
    },
  ]
  test('drops drafts, others, too-quiet rows and keys without a pr, and sorts by sinceMs', () => {
    const got = waitingCandidates(status, 50)
    expect(got.map((c) => c.id)).toEqual(['1', '7', '3'])
    expect(got[0]).toEqual({ repo: 'r', id: '1', title: 'one', quietMs: 100, sinceMs: 10 })
  })
  test('tolerates a non-list and a missing section', () => {
    expect(waitingCandidates(null, 1)).toEqual([])
    expect(waitingCandidates([{ title: 'x', rows: [] }], 1)).toEqual([])
  })
})

describe('newRepliesInMyThreads', () => {
  const t = (author: string, replies: object[]) => ({ author: { name: author }, created: '2026-01-01T00:00:00Z', replies })
  const r = (author: string, created: string, replies: object[] = []) => ({ author: { name: author }, created, replies })
  const cursor = '2026-01-02T00:00:00Z'
  test('another person replying after the cursor in my thread is true', () => {
    expect(newRepliesInMyThreads([t('me', [r('them', '2026-01-03T00:00:00Z')])], 'me', cursor)).toBe(true)
  })
  test('a nested reply counts', () => {
    expect(newRepliesInMyThreads([t('me', [r('me', '2026-01-01T12:00:00Z', [r('them', '2026-01-03T00:00:00Z')])])], 'me', cursor)).toBe(true)
  })
  test('my own reply is false', () => {
    expect(newRepliesInMyThreads([t('me', [r('me', '2026-01-03T00:00:00Z')])], 'me', cursor)).toBe(false)
  })
  test('a reply before the cursor is false', () => {
    expect(newRepliesInMyThreads([t('me', [r('them', '2026-01-01T12:00:00Z')])], 'me', cursor)).toBe(false)
  })
  test('a thread by someone else is false', () => {
    expect(newRepliesInMyThreads([t('them', [r('other', '2026-01-03T00:00:00Z')])], 'me', cursor)).toBe(false)
  })
  test('the threads document is read as its threads', () => {
    expect(newRepliesInMyThreads({ threads: [t('me', [r('them', '2026-01-03T00:00:00Z')])], truncated: false }, 'me', cursor)).toBe(true)
  })
})

describe('threadList', () => {
  test('a bare array, from a binary before the threads document, is the threads', () => {
    expect(threadList([{ id: 1 }])).toEqual([{ id: 1 }])
  })
  test('the threads document is its threads', () => {
    expect(threadList({ threads: [{ id: 1 }], truncated: true })).toEqual([{ id: 1 }])
  })
  test('anything else is no threads', () => {
    expect(threadList({ error: 'x' })).toEqual([])
    expect(threadList(null)).toEqual([])
  })
})
