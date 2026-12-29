<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import {
  AppButton, AppCopyButton, AppFilterPanel, AppNotice, AppSearch, AppSelect,
  AppTable, AppTableEmpty,
} from '@swarm-deploy/uikit'
import { ArrowRight, Search, X } from '@lucide/vue'
import { message, request, type Candidate, type Filter, type Result } from './api'
import { duration } from './timeline'

const props = defineProps<{ similar?: Filter }>()
const traceId = ref('')
const validId = computed(() => /^(?!0{32}$)[a-f0-9]{32}$/i.test(traceId.value.trim()))
const service = ref('')
const operation = ref('')
const manualOperation = ref(false)
const services = ref<string[]>([])
const operations = ref<{ label: string; value: string }[]>([])
const allOperations = { label: 'Все операции', value: '' }
const options = [
  { label: '15 минут', value: '15' }, { label: '1 час', value: '60' },
  { label: '6 часов', value: '360' }, { label: '24 часа', value: '1440' },
  { label: '7 дней', value: '10080' }, { label: '30 дней', value: '43200' },
]
const minutes = ref('60')
const errorsOnly = ref(false)
const attribute = ref<Filter>()
const busy = ref(false)
const applied = ref('')
const result = shallowRef<Result & { traces: Candidate[] }>()
const error = ref('')
const discoveryError = ref('')
const partial = ref(false)
const operationNote = ref('')
const initial = new AbortController()
let search: AbortController | undefined
onUnmounted(() => { initial.abort(); search?.abort() })

const moreServices = ref(false)
const moreOperations = ref(false)
const loadingServices = ref(false)
const loadingOperations = ref(false)

let serviceOffset = 0
let operationOffset = 0

async function discover() {
  if (loadingServices.value) return
  loadingServices.value = true
  try {
    const res = await request<Result & { services: string[] }>('services?offset=' + serviceOffset, initial.signal)
    serviceOffset += res.services.length
    services.value = [...new Set([...services.value, ...res.services.filter(Boolean)])]
    moreServices.value = res.services.length === 100 && res.completeness === 'PARTIAL'
    discoveryError.value = ''
    partial.value = res.completeness === 'PARTIAL'
    if (!service.value && services.value.length) {
      service.value = services.value[0]
      await run()
    }
  } catch {
    discoveryError.value = 'Список сервисов недоступен. Введите имя вручную.'
  } finally {
    loadingServices.value = false
  }
}

let operationRequest: AbortController | undefined
async function loadOperations(value: string, controller: AbortController) {
  loadingOperations.value = true
  try {
    const data = await request<Result & { operations: string[] }>(
      'operations?service=' + encodeURIComponent(value) + '&offset=' + operationOffset, controller.signal)
    if (controller.signal.aborted) return
    operationOffset += data.operations.length
    const names = new Set([...operations.value.map(op => op.value), ...data.operations.filter(Boolean)])
    operations.value = [...names].map(name => ({ label: name, value: name }))
    moreOperations.value = data.operations.length === 100 && data.completeness === 'PARTIAL'
    operationNote.value = !names.size ? 'Операции не найдены.' : data.completeness === 'PARTIAL' ? 'Список операций неполный.' : ''
  } catch {
    if (!controller.signal.aborted) operationNote.value = 'Список операций недоступен.'
  } finally {
    if (!controller.signal.aborted) loadingOperations.value = false
  }
}

watch(service, (value, _, cleanup) => {
  operationOffset = 0
  operations.value = []
  operationNote.value = ''
  operation.value = ''
  manualOperation.value = false
  if (value !== attribute.value?.service) attribute.value = undefined
  moreOperations.value = false
  loadingOperations.value = false
  if (!value) return
  const controller = operationRequest = new AbortController()
  const timer = setTimeout(() => loadOperations(value, controller), 250)
  cleanup(() => { clearTimeout(timer); controller.abort() })
})

watch(() => props.similar, filter => {
  if (!filter) return
  attribute.value = filter
  service.value = filter.service
  errorsOnly.value = false
  operation.value = ''
  manualOperation.value = false
  void run()
}, { immediate: true })

function toggleOperationInput() {
  operation.value = ''
  manualOperation.value = !manualOperation.value
}

function onOperationEnter(event: KeyboardEvent) {
  // Typing in the menu filters options. Only a selection changes the form.
  if (event.target instanceof HTMLInputElement) event.preventDefault()
}

async function run() {
  const name = service.value
  if (!name) return
  search?.abort()
  const controller = search = new AbortController()
  busy.value = true
  error.value = ''
  result.value = undefined
  const end = Math.floor(Date.now() / 1000)
  const filter = attribute.value
  const summary = [name, operation.value, options.find(o => o.value === minutes.value)?.label,
    errorsOnly.value && 'Только ERROR', filter && filter.attr.key + ' = ' + filter.attr.value].filter(Boolean).join(' · ')
  try {
    const res = await request<Result & { traces: Candidate[] }>('search', controller.signal, {
      serviceName: name, operationName: operation.value, errorsOnly: errorsOnly.value,
      from: new Date((end - Number(minutes.value) * 60) * 1000).toISOString(),
      to: new Date(end * 1000).toISOString(), limit: 100,
      ...(filter && {
        [filter.source + 'Attributes']: { [filter.attr.key]: filter.attr.value },
        [filter.source + 'AttributeTypes']: { [filter.attr.key]: filter.attr.type },
      }),
    })
    if (!controller.signal.aborted) {
      result.value = res
      applied.value = summary
    }
  } catch (e) {
    if (!controller.signal.aborted) error.value = message(e)
  } finally {
    if (!controller.signal.aborted) busy.value = false
  }
}
function open(id: string) {
  location.hash = '/' + id.trim()
}
const shortId = (id: string) => id.slice(0, 8) + '…' + id.slice(-6)
const date = new Intl.DateTimeFormat('ru', { dateStyle: 'short', timeStyle: 'medium' })
void discover()
</script>

<template>
  <div class="page-title">
    <h1>Трейсы</h1>
    <form class="direct bar" @submit.prevent="validId && open(traceId)">
      <AppSearch v-model="traceId" label="Trace ID" placeholder="Trace ID · 32 символа" />
      <AppButton type="submit" variant="secondary" :disabled="!validId">Открыть <ArrowRight :size="15" /></AppButton>
    </form>
  </div>
  <form class="filters" @submit.prevent="run">
    <AppFilterPanel panel-id="search-filters" :columns="4" toggle-label="Фильтры">
      <label>Сервис
        <input v-model="service" class="field" placeholder="service.name" list="service-names" required />
        <datalist id="service-names"><option v-for="name in services" :key="name" :value="name" /></datalist>
      </label>
      <div class="filter-select">Операция
        <AppSearch v-if="manualOperation" v-model="operation" label="Операция" placeholder="Точное имя операции" />
        <AppSelect v-else :key="service" v-model="operation" :options="operations" :reset-option="allOperations"
          label="Операция" searchable search-label="Поиск операций" empty-message="Нет совпадений" locale="ru"
          @keydown.enter="onOperationEnter" />
      </div>
      <div class="filter-select">Период
        <AppSelect v-model="minutes" :options="options" label="Период" locale="ru" />
      </div>
      <div class="bar form-actions">
        <label class="bar"><input v-model="errorsOnly" type="checkbox" />Только ERROR</label>
        <AppButton type="submit" :loading="busy" :disabled="busy || !service.trim()"><Search :size="15" />Найти</AppButton>
      </div>
      <template #after>
        <div v-if="attribute" class="bar chip">
          <code>{{ attribute.source }} · {{ attribute.attr.key }} = {{ attribute.attr.value }}</code>
          <AppButton icon-only compact variant="ghost" aria-label="Убрать условие" @click="attribute = undefined; run()"><X :size="15" /></AppButton>
        </div>
      </template>
    </AppFilterPanel>
  </form>
  <p v-if="discoveryError || partial || operationNote" class="muted">
    {{ discoveryError || (partial ? 'Список сервисов неполный.' : '') }} {{ operationNote }}
    <button v-if="moreServices" type="button" class="text-button" :disabled="loadingServices" @click="discover">Ещё сервисы</button>
    <button v-if="moreOperations && operationRequest" type="button" class="text-button" :disabled="loadingOperations"
      @click="loadOperations(service, operationRequest)">Ещё операции</button>
    <button v-if="operationNote" type="button" class="text-button" @click="toggleOperationInput">
      {{ manualOperation ? 'Выбрать из списка' : 'Ввести операцию вручную' }}
    </button>
  </p>
  <AppNotice v-if="error" role="alert">{{ error }}</AppNotice>
  <AppTableEmpty v-else-if="busy" role="status" message="Поиск трейсов…" />
  <template v-else-if="result">
    <p class="muted applied" role="status">{{ applied }} · Найдено {{ result.traces.length }}</p>
    <p v-if="result.completeness === 'PARTIAL'" role="status" class="warning">Источник вернул часть результатов. Сузьте период или фильтры.</p>
    <AppTableEmpty v-if="!result.traces.length" message="Трейсы не найдены" />
    <AppTable v-else compact fixed label="Результаты поиска" table-class="results">
      <template #head>
        <tr><th>Корневая операция</th><th class="when">Начало</th><th>Длительность</th><th class="trace-id">Trace ID</th></tr>
      </template>
      <tr v-for="row in result.traces" :key="row.traceId" class="clickable">
        <td>
          <a class="row-link" :href="'#/' + row.traceId">{{ row.rootOperation || row.traceId }}</a>
          <div class="muted">{{ row.rootService || 'Корневой сервис неизвестен' }}</div>
          <time v-if="row.startTime" class="mobile-date muted" :datetime="row.startTime">{{ date.format(new Date(row.startTime)) }}</time>
          <div class="mobile-id">
            <code :title="row.traceId">{{ shortId(row.traceId) }}</code>
            <AppCopyButton :value="row.traceId" label="Скопировать Trace ID" copied-label="Скопировано" />
          </div>
        </td>
        <td class="when"><time v-if="row.startTime" :datetime="row.startTime">{{ date.format(new Date(row.startTime)) }}</time><template v-else>—</template></td>
        <td>{{ row.duration ? duration(Number(row.duration.slice(0, -1)) * 1e9) : '—' }}</td>
        <td class="trace-id">
          <div class="bar">
            <code :title="row.traceId">{{ shortId(row.traceId) }}</code>
            <AppCopyButton :value="row.traceId" label="Скопировать Trace ID" copied-label="Скопировано" />
          </div>
        </td>
      </tr>
    </AppTable>
  </template>
  <p class="muted" v-else>Введите имя сервиса или откройте трейс по ID.</p>
</template>
