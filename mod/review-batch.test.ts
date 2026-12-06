import { describe, expect, test } from 'claude-code/testing'

import { chainEntries, parseBatch, withMergeOrder } from './review/batch'
import type { Batch, Finding } from './review/batch'

const inline = (o: Partial<Finding> = {}): Finding => ({
  tag: 'important', side: false, file: 'a.ts', line: 3, lineType: 'ADDED', replyTo: null, text: 'inline text', evidence: 'EVIDENCE-SECRET', ...o,
})
const reply = (o: Partial<Finding> = {}): Finding => ({
  tag: 'question', side: false, file: null, line: null, lineType: null, replyTo: '7', text: 'reply text', evidence: 'EVIDENCE-SECRET', ...o,
})
const batch = (o: Partial<Batch> = {}): Batch => ({ summary: 'the summary', mergeOrder: null, findings: [], dropped: [], ...o })
const ctx = (mine: string[] = [], resolved: string[] = []) => ({
  org: 'org', repo: 'repo', id: '12', myThreads: new Set(mine), resolvedThreads: new Set(resolved),
})
const raw = (o: object = {}) => JSON.stringify({ summary: null, mergeOrder: null, findings: [], dropped: [], ...o })
const tools = (b: Batch, c = ctx()) => chainEntries(b, c).entries.map((e) => e.tool.replace('mcp__antler__', ''))

describe('parseBatch', () => {
  test('accepts a well-formed batch and keeps optional resolve/reopen', () => {
    const b = parseBatch(raw({ summary: 's', findings: [inline(), reply({ resolve: true, reopen: false })] }))
    expect('error' in b).toBe(false)
    if ('error' in b) return
    expect(b.findings.length).toBe(2)
    expect(b.findings[1].resolve).toBe(true)
    expect(b.findings[0].resolve).toBe(undefined)
  })
  test('rejects a finding with both replyTo and file, naming it', () => {
    const b = parseBatch(raw({ findings: [inline(), inline({ replyTo: '7' })] }))
    expect('error' in b && b.error).toContain('1')
  })
  test('rejects a reply that carries a line, and an inline with no line', () => {
    expect('error' in parseBatch(raw({ findings: [reply({ line: 2 })] }))).toBe(true)
    expect('error' in parseBatch(raw({ findings: [inline({ line: null })] }))).toBe(true)
    expect('error' in parseBatch(raw({ findings: [inline({ lineType: null })] }))).toBe(true)
  })
  test('rejects a neither-reply-nor-inline finding', () => {
    expect('error' in parseBatch(raw({ findings: [inline({ file: null, line: null, lineType: null })] }))).toBe(true)
  })
  test('rejects bad json, wrong shapes and an unknown tag, without throwing', () => {
    for (const t of ['{nope', '[]', 'null', '"x"', raw({ findings: 'x' }), raw({ findings: [inline({ tag: 'huge' as never })] }),
      raw({ findings: [inline({ text: 5 as never })] }), raw({ findings: [inline({ side: 'no' as never })] }),
      raw({ findings: [reply({ resolve: 'yes' as never })] }), raw({ dropped: [{ text: 1, reason: 'x' }] }),
      raw({ summary: 3 }), JSON.stringify({ summary: null, findings: [], dropped: [] })]) {
      expect('error' in parseBatch(t)).toBe(true)
    }
    const e = parseBatch(raw({ findings: [inline(), inline({ tag: 'huge' as never })] }))
    expect('error' in e && e.error).toContain('1')
  })
})

describe('withMergeOrder', () => {
  test('puts the merge-order line first', () => {
    expect(withMergeOrder(batch({ mergeOrder: 'merge #5 first', summary: 'body' })).summary).toBe('merge #5 first\nbody')
  })
  test('does not repeat a summary that already starts with it', () => {
    const mo = 'Merge #5 before this one because they overlap in a.ts'
    const s = `${mo.slice(0, 40)} and then some\nbody`
    expect(withMergeOrder(batch({ mergeOrder: mo, summary: s })).summary).toBe(s)
  })
  test('a null summary becomes the merge order; no merge order changes nothing', () => {
    expect(withMergeOrder(batch({ mergeOrder: 'm', summary: null })).summary).toBe('m')
    expect(withMergeOrder(batch({ mergeOrder: null, summary: 's' })).summary).toBe('s')
  })
  test('does not mutate its input', () => {
    const b = batch({ mergeOrder: 'm', summary: 's' })
    withMergeOrder(b)
    expect(b.summary).toBe('s')
  })
})

describe('chainEntries', () => {
  test('orders summary, then replies, then inline comments', () => {
    const b = batch({ findings: [inline({ text: 'i0' }), reply({ text: 'r1' }), inline({ text: 'i2' }), reply({ text: 'r3', replyTo: '8' })] })
    const { entries, refs } = chainEntries(b, ctx())
    expect(entries.map((e) => e.args.message)).toEqual(['the summary', 'r1', 'r3', 'i0', 'i2'])
    expect(refs.map((r) => [r.finding, r.role])).toEqual([['summary', 'summary'], [1, 'reply'], [3, 'reply'], [0, 'inline'], [2, 'inline']])
    expect(refs.map((r) => r.entry)).toEqual([0, 1, 2, 3, 4])
  })
  test('the summary is held on strike and carries no anchor', () => {
    const e = chainEntries(batch(), ctx()).entries[0]
    expect(e.heldOnStrike).toBe(true)
    expect(e.tool).toBe('mcp__antler__pr_comment')
    expect(e.args).toEqual({ id: '12', repo: ['repo'], for: 'org', message: 'the summary' })
    expect(chainEntries(batch({ findings: [inline()] }), ctx()).entries[1].heldOnStrike).toBe(undefined)
  })
  test('an inline comment carries its anchor and no reply', () => {
    const e = chainEntries(batch({ summary: null, findings: [inline({ lineType: 'REMOVED' })] }), ctx()).entries[0]
    expect(e.args).toEqual({ id: '12', repo: ['repo'], for: 'org', message: 'inline text', file: 'a.ts', line: 3, line_type: 'REMOVED' })
  })
  test('a reply carries reply and no anchor', () => {
    const e = chainEntries(batch({ summary: null, findings: [reply()] }), ctx()).entries[0]
    expect(e.args).toEqual({ id: '12', repo: ['repo'], for: 'org', message: 'reply text', reply: '7' })
  })
  test('blocker is set only on a non-side blocker', () => {
    const b = batch({ summary: null, findings: [
      inline({ tag: 'blocker' }), inline({ tag: 'blocker', side: true }), inline({ tag: 'important' }), reply({ tag: 'blocker' }),
    ] })
    const bl = chainEntries(b, ctx()).entries.map((e) => e.args.blocker)
    // replies first: [reply blocker, inline blocker, inline side blocker, inline important]
    expect(bl).toEqual([true, true, undefined, undefined])
  })
  test('resolve and reopen are dropped, the reply kept, on a thread that is not mine', () => {
    const b = batch({ summary: null, findings: [reply({ resolve: true, reopen: true })] })
    expect(tools(b, ctx([], ['7']))).toEqual(['pr_comment'])
  })
  test('resolve on my thread follows the reply, in one group', () => {
    const b = batch({ summary: null, findings: [inline(), reply({ resolve: true })] })
    const { entries, refs } = chainEntries(b, ctx(['7']))
    expect(entries.map((e) => e.tool.replace('mcp__antler__', ''))).toEqual(['pr_comment', 'comment_resolve', 'pr_comment'])
    expect(entries[1].args).toEqual({ id: '12', comment_id: '7', repo: ['repo'], for: 'org' })
    expect(entries[0].group).toBe(1)
    expect(entries[1].group).toBe(1)
    expect(entries[2].group).toBe(undefined)
    expect(refs.map((r) => r.role)).toEqual(['reply', 'resolve', 'inline'])
    expect(refs[1].finding).toBe(1)
  })
  test('reopen precedes the reply only for a resolved thread of mine', () => {
    const b = batch({ summary: null, findings: [reply({ reopen: true })] })
    expect(tools(b, ctx(['7'], ['7']))).toEqual(['comment_unresolve', 'pr_comment'])
    expect(tools(b, ctx(['7'], []))).toEqual(['pr_comment'])
    expect(tools(b, ctx([], ['7']))).toEqual(['pr_comment'])
    const { entries } = chainEntries(b, ctx(['7'], ['7']))
    expect(entries[0].args.comment_id).toBe('7')
    expect(entries.map((e) => e.group)).toEqual([0, 0])
  })
  test('reopen, reply and resolve all in order', () => {
    const b = batch({ summary: null, findings: [reply({ reopen: true, resolve: true })] })
    expect(tools(b, ctx(['7'], ['7']))).toEqual(['comment_unresolve', 'pr_comment', 'comment_resolve'])
  })
  // A resolve goes once per thread, after the last reply into it: a second
  // reply into a thread already resolved is refused by the server.
  test('one resolve per thread, after the thread’s last reply, in the group of the reply that asked for it', () => {
    const b = batch({ summary: null, findings: [
      reply({ text: 'a', resolve: true }), reply({ text: 'b', replyTo: '8' }), reply({ text: 'c', resolve: true }), reply({ text: 'd' }),
    ] })
    const { entries, refs } = chainEntries(b, ctx(['7', '8']))
    expect(entries.map((e) => (e.tool.endsWith('pr_comment') ? e.args.message : `${e.tool.replace('mcp__antler__', '')} ${e.args.comment_id}`))).toEqual(['a', 'b', 'c', 'd', 'comment_resolve 7'])
    // The last reply that asked for it owns it: striking that reply takes the resolve with it.
    expect(entries[4].group).toBe(2)
    expect(refs[4]).toEqual({ entry: 4, finding: 2, role: 'resolve' })
  })
  test('one unresolve per thread, before the thread’s first reply', () => {
    const b = batch({ summary: null, findings: [reply({ text: 'a', reopen: true }), reply({ text: 'b', reopen: true })] })
    expect(tools(b, ctx(['7'], ['7']))).toEqual(['comment_unresolve', 'pr_comment', 'pr_comment'])
    expect(chainEntries(b, ctx(['7'], ['7'])).entries[0].group).toBe(0)
  })
  test('evidence and dropped text appear in no entry', () => {
    const b = batch({ findings: [inline(), reply({ resolve: true })], dropped: [{ text: 'DROPPED-SECRET', reason: 'REASON-SECRET' }] })
    const s = JSON.stringify(chainEntries(b, ctx(['7'])).entries)
    expect(s).not.toContain('EVIDENCE-SECRET')
    expect(s).not.toContain('DROPPED-SECRET')
    expect(s).not.toContain('REASON-SECRET')
  })
  test('no summary and no findings gives no entries', () => {
    expect(chainEntries(batch({ summary: null }), ctx())).toEqual({ entries: [], refs: [] })
  })
})
