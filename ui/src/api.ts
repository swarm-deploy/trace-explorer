export type Attribute = { key: string; value: string; filter?: boolean; type?: string }
export type Filter = { service: string; source: 'span' | 'resource'; attr: Attribute }
export type Span = {
  id: string
  parent: string
  name: string
  kind: string
  status: string
  diagnosis?: string
  start: string
  end: string
  resource: number
  scope: number
  attributes: Attribute[]
  events?: { name: string; time: string; attributes: Attribute[] }[]
  links?: { trace: string; span: string; attributes: Attribute[] }[]
}
export type Result = { completeness: 'UNKNOWN' | 'PARTIAL' | 'COMPLETE' }
export type Trace = Result & {
  resources: Attribute[][]
  scopes: { name: string; version: string; attributes: Attribute[] }[]
  spans: Span[]
  partialDetails?: boolean
}
export type Candidate = {
  traceId: string
  rootService: string
  rootOperation: string
  startTime?: string
  duration?: string
}

const errors: Record<number, string> = {
  400: 'Проверьте параметры запроса.',
  404: 'Трейс не найден.',
  413: 'Превышен лимит запроса, ответа или источника.',
  422: 'Источник не поддерживает эти условия поиска.',
  502: 'Источник недоступен или вернул некорректные данные.',
  504: 'Источник не ответил вовремя.',
}

export async function request<T>(path: string, signal: AbortSignal, body?: object): Promise<T> {
  const response = await fetch('api/' + path, {
    signal,
    ...(body && { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  })
  if (!response.ok) throw new Error(errors[response.status] || 'Не удалось выполнить запрос.')
  return response.json()
}

export function message(e: unknown) {
  return e instanceof Error && !(e instanceof TypeError) ? e.message : 'Не удалось получить данные.'
}
