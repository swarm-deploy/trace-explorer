import type { Attribute } from './api.ts'

type Fields = Record<string, string>
type Rule = [title: string, fields: Fields, summary?: string[]]

// A section describes an operation, not a prefix. Both generations of a
// convention keep their exact recorded keys and values.
const operations: Rule[] = [
  ['HTTP', {
    'http.request.method': 'Метод', 'http.method': 'Метод', 'http.route': 'Маршрут',
    'http.response.status_code': 'Код ответа', 'http.status_code': 'Код ответа',
    'url.scheme': 'Схема',
    'http.request.body.size': 'Запрос, байт', 'http.response.body.size': 'Ответ, байт',
  }, ['http.response.status_code', 'http.status_code']],
  ['База данных', {
    'db.system.name': 'СУБД', 'db.system': 'СУБД', 'db.namespace': 'База', 'db.name': 'База',
    'db.operation.name': 'Операция', 'db.operation': 'Операция', 'db.collection.name': 'Таблица / коллекция',
    'db.response.status_code': 'Код ответа',
  }, ['db.system.name', 'db.system']],
  ['RPC', {
    'rpc.system.name': 'Протокол', 'rpc.system': 'Протокол', 'rpc.service': 'Сервис',
    'rpc.method': 'Метод', 'rpc.status_code': 'Статус RPC', 'rpc.grpc.status_code': 'Код gRPC',
  }, ['rpc.system.name', 'rpc.system']],
  ['Сообщения', {
    'messaging.system.name': 'Брокер', 'messaging.system': 'Брокер',
    'messaging.destination.name': 'Назначение', 'messaging.destination': 'Назначение',
    'messaging.operation.name': 'Операция', 'messaging.operation': 'Операция',
    'messaging.operation.type': 'Тип', 'messaging.destination.partition.id': 'Партиция',
  }, ['messaging.system.name', 'messaging.system']],
  ['Инструмент GenAI', {
    'gen_ai.tool.name': 'Имя', 'gen_ai.tool.type': 'Тип', 'gen_ai.tool.call.id': 'ID вызова',
  }, ['gen_ai.tool.name']],
  ['GenAI', {
    'gen_ai.operation.name': 'Операция', 'gen_ai.provider.name': 'Провайдер', 'gen_ai.system': 'Провайдер',
    'gen_ai.request.model': 'Модель запроса', 'gen_ai.response.model': 'Модель ответа',
    'gen_ai.usage.input_tokens': 'Входные токены', 'gen_ai.usage.output_tokens': 'Выходные токены',
    'gen_ai.usage.prompt_tokens': 'Входные токены', 'gen_ai.usage.completion_tokens': 'Выходные токены',
  }, ['gen_ai.request.model']],
  ['Объект операции', {
    'swarm-deploy.resource.stack.name': 'Стек', 'swarm-deploy.resource.service.name': 'Сервис',
    'swarm-deploy.resource.network.name': 'Сеть', 'swarm-deploy.resource.network.id': 'ID сети',
  }],
  ['Ошибка', { 'error.type': 'Тип', 'error.message': 'Диагноз' }, ['error.type']],
  ['Исключение', { 'exception.type': 'Тип', 'exception.message': 'Диагноз', 'exception.escaped': 'Вышло за границу спана' }],
  ['Соединение', {
    'server.address': 'Сервер', 'server.port': 'Порт сервера', 'client.address': 'Клиент',
    'client.port': 'Порт клиента', 'network.peer.address': 'Удалённый адрес', 'network.peer.port': 'Удалённый порт',
    'network.local.address': 'Локальный адрес', 'network.local.port': 'Локальный порт',
    'network.transport': 'Транспорт', 'network.type': 'Тип сети', 'network.protocol.name': 'Протокол',
    'network.protocol.version': 'Версия протокола',
    'net.peer.name': 'Сервер', 'net.peer.port': 'Порт сервера', 'net.transport': 'Транспорт',
  }, ['server.address', 'net.peer.name']],
  ['Код', {
    'code.function.name': 'Функция', 'code.function': 'Функция', 'code.namespace': 'Пакет',
    'code.file.path': 'Файл', 'code.filepath': 'Файл', 'code.line.number': 'Строка', 'code.lineno': 'Строка',
  }],
]
const resources: Rule[] = [
  ['Сервис', {
    'service.name': 'Имя', 'service.version': 'Версия', 'service.namespace': 'Пространство имён',
    'service.instance.id': 'Экземпляр', 'deployment.environment.name': 'Окружение', 'deployment.environment': 'Окружение',
  }, ['service.name']],
  ['Docker Swarm', {
    'docker.swarm.stack.name': 'Стек', 'docker.swarm.service.name': 'Сервис Swarm',
    'docker.swarm.node.name': 'Нода', 'docker.swarm.task.name': 'Задача', 'docker.swarm.task.slot': 'Слот',
    'docker.swarm.service.id': 'ID сервиса', 'docker.swarm.node.id': 'ID ноды', 'docker.swarm.task.id': 'ID задачи',
  }, ['docker.swarm.node.name']],
  ['Контейнер', {
    'container.name': 'Имя', 'container.id': 'ID', 'container.image.name': 'Образ', 'container.image.tag': 'Тег',
  }],
  ['Хост', { 'host.name': 'Имя', 'host.arch': 'Архитектура', 'os.type': 'ОС' }, ['host.name']],
  ['Kubernetes', {
    'k8s.cluster.name': 'Кластер', 'k8s.namespace.name': 'Пространство имён', 'k8s.node.name': 'Нода',
    'k8s.pod.name': 'Pod', 'k8s.deployment.name': 'Deployment',
  }],
  ['Telemetry SDK', {
    'telemetry.sdk.name': 'SDK', 'telemetry.sdk.language': 'Язык', 'telemetry.sdk.version': 'Версия',
  }, ['telemetry.sdk.language']],
]

export type Group = { title: string; summary: string; rows: (Attribute & { label: string })[] }

export function groups(attrs: Attribute[], resource: boolean, query: string): Group[] {
  const term = query.trim().toLowerCase()
  const rules = resource ? resources : operations
  const result: Group[] = []
  const remaining = new Set(attrs)
  for (const [title, fields, hints = []] of [...rules, ['Прочие атрибуты', {}] as Rule]) {
    const rows: Group['rows'] = []
    const order = Object.keys(fields)
    for (const a of remaining) {
      if (order.length && !Object.hasOwn(fields, a.key)) continue
      remaining.delete(a)
      const label = order.length ? fields[a.key] : a.key
      if ([a.key, label, a.value, title].some(text => text.toLowerCase().includes(term))) rows.push({ ...a, label })
    }
    if (!rows.length) continue
    rows.sort((a, b) => order.indexOf(a.key) - order.indexOf(b.key) || a.key.localeCompare(b.key))
    const hint = hints.map(key => rows.find(a => a.key === key)?.value).find(Boolean)
    const port = title === 'Соединение' && rows.find(a => a.key === 'server.port' || a.key === 'net.peer.port')?.value
    result.push({ title, rows, summary: hint ? hint + (port ? ':' + port : '') : '' })
  }
  return result
}
