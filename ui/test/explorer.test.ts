import assert from 'node:assert/strict'
import test from 'node:test'
import { groups } from '../src/semconv.ts'
import { timeline, offset } from '../src/timeline.ts'
import type { Span, Trace } from '../src/api.ts'

const start = '1798569557820937824'
function span(id: string, parent = '', diff = 0, attrs: Record<string, string> = {}): Span {
  return {
    id, parent, start: String(BigInt(start) + BigInt(diff)), end: String(BigInt(start) + BigInt(diff + 7)),
    resource: 0, scope: 0, name: 'GET /orders', kind: 'SERVER', status: 'UNSET',
    attributes: Object.entries(attrs).map(([key, value]) => ({ key, value })),
  }
}
function fixture(spans: Span[]): Trace {
  return { spans, resources: [[{ key: 'service.name', value: 'orders' }]], scopes: [], completeness: 'UNKNOWN' }
}

test('rebuilds the parent path in shuffled input and preserves nanosecond offsets', () => {
  const failed = { ...span('db', 'child', 3), status: 'ERROR', diagnosis: 'constraint' }
  const model = timeline(fixture([failed, span('sibling', 'root', 4), span('root'), span('child', 'root', 1)]))
  assert.deepEqual(model.ordered.map(r => [r.id, r.depth]), [['root', 0], ['child', 1], ['db', 2], ['sibling', 1]])
  assert.deepEqual(model.ordered.filter(r => model.path.has(r.id)).map(r => r.id), ['root', 'child', 'db'])
  assert.equal(model.selection('db')?.row.offset, 3)
  assert.equal(model.length, 11)
  assert.equal(offset(start, failed.start), '+3 нс')
})

test('opens the whole trace until a recorded span is requested', () => {
  const root = span('root')
  const failed = { ...span('db', 'root', 1), status: 'ERROR', diagnosis: 'constraint' }
  const model = timeline(fixture([root, failed]))
  assert.equal(timeline(fixture([root])).selection(), undefined)
  assert.equal(model.selection(), undefined)
  assert.equal(model.selection('missing'), undefined)
  assert.equal(model.selection('root')?.failedChild?.id, 'db')
  assert.equal(model.selection('db')?.parent?.id, 'root')
})

test('protocol evidence does not inflate the explicit OTel error count', () => {
  const result = timeline(fixture([
    span('server', '', 0, { 'http.status_code': '404' }),
    span('rpc', 'server', 1, { 'rpc.status_code': 'DEADLINE_EXCEEDED' }),
    span('ok', 'server', 2, { 'rpc.grpc.status_code': '0' }),
  ]))
  assert.equal(result.errors, 0)
  assert.deepEqual([...result.path], ['server', 'rpc'])
})

test('keeps orphans and cycles visible without assuming a root', () => {
  const model = timeline(fixture([span('leaf', 'b'), span('b', 'c'), span('c', 'b'), span('d', 'missing')]))
  assert.equal(model.root, undefined)
  assert.equal(model.ordered.length, 4)
  assert.equal(model.selection('d')?.row.missingParent, true)
  assert.deepEqual(model.ordered.filter(r => r.cycle).map(r => r.id).sort(), ['b', 'c'])
})

test('groups by meaning, keeping legacy and unknown keys searchable', () => {
  const attrs = span('db', '', 0, {
    'db.system': 'postgresql', 'db.namespace': 'shop', 'db.operation.name': 'INSERT',
    'server.address': 'primary', 'server.port': '5432', 'orders.attempt': '2',
  }).attributes
  const sections = groups(attrs, false, '')
  assert.deepEqual(sections.map(s => s.title), ['База данных', 'Соединение', 'Прочие атрибуты'])
  assert.equal(sections[1].summary, 'primary:5432')
  assert.equal(sections.flatMap(s => s.rows).length, attrs.length)
  for (const q of ['DB.SYSTEM', 'СУБД', 'postgre']) {
    assert.equal(groups(attrs, false, q)[0].rows[0].key, 'db.system')
  }
  assert.equal(groups(attrs, false, 'attempt')[0].rows[0].value, '2')
})

test('separates the Swarm service running the emitter from its operation target', () => {
  const resource = span('s', '', 0, {
    'service.name': 'agent', 'docker.swarm.service.name': 'prod_agent',
  })
  const operation = span('x', '', 0, {
    'swarm-deploy.resource.service.name': 'prod_api', 'gen_ai.tool.name': 'service_runtime',
  })
  assert.deepEqual(groups(resource.attributes, true, '').map(g => g.title), ['Сервис', 'Docker Swarm'])
  assert.deepEqual(groups(operation.attributes, false, '').map(g => g.title), ['Инструмент GenAI', 'Объект операции'])
})

test('shows the operation target network and keeps unclassified fields searchable', () => {
  const attrs = span('swarm.GetNetwork', '', 0, {
    'swarm-deploy.resource.network.id': '6ksmpy4s11oxq58agsipjda0l',
    'swarm-deploy.resource.network.name': 'prod_frontend', 'custom:region': 'Москва / зона №2',
  }).attributes
  const [network, other] = groups(attrs, false, '')
  assert.equal(network.title, 'Объект операции')
  assert.deepEqual(network.rows.map(a => [a.label, a.value]), [['Сеть', 'prod_frontend'], ['ID сети', '6ksmpy4s11oxq58agsipjda0l']])
  assert.equal(other.title, 'Прочие атрибуты')
  assert.equal(groups(attrs, false, 'москва')[0].rows[0].key, 'custom:region')
})
