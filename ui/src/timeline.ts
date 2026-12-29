import type { Trace, Span } from './api.ts'

export function duration(ns: number): string {
  const n = Math.abs(ns)
  const [divisor, suffix] = n >= 1e9 ? [1e9, 'с'] : n >= 1e6 ? [1e6, 'мс'] : n >= 1e3 ? [1e3, 'мкс'] : [1, 'нс']
  return Number((ns / divisor).toFixed(2)) + ' ' + suffix
}

export function offset(start: string, time: string) {
  const value = Number(BigInt(time) - BigInt(start))
  return (value >= 0 ? '+' : '') + duration(value)
}

export function evidence(span: Span) {
  if (span.diagnosis) return span.diagnosis
  const attr = new Map(span.attributes.map(a => [a.key, a.value]))
  const http = Number(attr.get('http.response.status_code') ?? attr.get('http.status_code'))
  if (http >= 400 && http < 600) return 'HTTP ' + http
  const rpc = attr.get('rpc.status_code') ?? attr.get('rpc.grpc.status_code')
  if (rpc && rpc !== '0' && rpc !== 'OK') return 'RPC ' + rpc
  if (attr.has('error.type')) return attr.get('error.type')
  if (attr.has('exception.type') || span.events?.some(e => e.name === 'exception' || e.attributes.some(a => a.key === 'exception.type'))) return 'exception'
}

export type Row = Span & {
  service: string
  offset: number
  elapsed: number
  depth: number
  missingParent: boolean
  cycle: boolean
  problem?: string
}

// Build a forest without recursion. Keep the recorded parent ID even for a
// disconnected branch or a cycle. Never assign a synthetic parent.
export function timeline(trace: Trace) {
  const services = trace.resources.map(attrs => attrs.find(a => a.key === 'service.name')?.value || '')
  const first = trace.spans.reduce((min, s) => BigInt(s.start) < min ? BigInt(s.start) : min, BigInt(trace.spans[0].start))
  const rows: Row[] = trace.spans.map(s => ({
    ...s, service: services[s.resource], elapsed: Number(BigInt(s.end) - BigInt(s.start)),
    offset: Number(BigInt(s.start) - first), depth: 0, missingParent: false, cycle: false, problem: evidence(s),
  })).sort((a, b) => a.offset - b.offset || a.id.localeCompare(b.id))
  const byId = new Map(rows.map(row => [row.id, row]))
  const children = new Map<string, Row[]>()
  const roots: Row[] = []
  const path = new Set<string>()
  let length = 0
  for (const row of rows) {
    length = Math.max(length, row.offset + row.elapsed)
    row.missingParent = !!row.parent && !byId.has(row.parent)
    if (!row.parent || row.missingParent) roots.push(row)
    else {
      const group = children.get(row.parent) ?? []
      group.push(row)
      children.set(row.parent, group)
    }
    if (row.status === 'ERROR' || row.problem) {
      let ancestor: Row | undefined = row
      while (ancestor && !path.has(ancestor.id)) {
        path.add(ancestor.id)
        ancestor = byId.get(ancestor.parent)
      }
    }
  }

  const ordered: Row[] = []
  const visited = new Set<string>()
  function visit(root: Row) {
    const stack = [root]
    while (stack.length) {
      const row = stack.pop()!
      if (visited.has(row.id)) continue
      visited.add(row.id)
      ordered.push(row)
      const group = children.get(row.id) ?? []
      for (let i = group.length - 1; i >= 0; i--) {
        if (visited.has(group[i].id)) continue
        group[i].depth = row.depth + 1
        stack.push(group[i])
      }
    }
  }
  roots.forEach(visit)
  for (const row of rows) {
    if (visited.has(row.id)) continue
    const branch = new Set<string>()
    let p = row
    while (!branch.has(p.id)) {
      branch.add(p.id)
      p = byId.get(p.parent)!
    }
    const start = p
    do {
      p.cycle = true
      p = byId.get(p.parent)!
    } while (p !== start)
    visit(start)
  }
  function selection(spanId?: string) {
    const row = spanId ? byId.get(spanId) : undefined
    if (!row) return
    return {
      row, parent: byId.get(row.parent),
      failedChild: children.get(row.id)?.find(child => child.status === 'ERROR' && !child.cycle),
    }
  }
  return { ordered, path, length, selection, errors: ordered.filter(row => row.status === 'ERROR').length,
    root: roots.find(row => !row.parent), services: new Set(services.filter(Boolean)).size }
}
