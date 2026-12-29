<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { AppButton, AppCopyButton, AppSearch, AppStatusBadge, AppTable, AppTabList } from '@swarm-deploy/uikit'
import { Braces, ChevronRight, CircleAlert, Search, Timer } from '@lucide/vue'
import Attributes from './Attributes.vue'
import { duration, offset, type Row } from './timeline'
import type { Attribute, Filter, Trace } from './api'

const props = defineProps<{
  trace: Trace
  row: Row
  parent?: Row
  failedChild?: Row
  permalink: string
}>()
const emit = defineEmits<{ select: [row: Row]; filter: [filter: Filter] }>()
const tab = ref('span')
const query = ref('')
const keys = ref(false)
const scope = computed(() => props.trace.scopes[props.row.scope])
const exception = computed(() => props.row.events?.find(e => e.name === 'exception' || e.attributes.some(a => a.key === 'exception.type')))
const tabs = computed(() => {
  const values = [{ value: 'span', label: 'Спан' }, { value: 'resource', label: 'Ресурс' }]
  if (props.row.events?.length) values.push({ value: 'events', label: 'События' })
  if (props.row.links?.length) values.push({ value: 'links', label: 'Связи' })
  return values.map(item => ({ ...item, id: 'tab-' + item.value, panelId: 'span-data' }))
})
watch(() => props.row, () => {
  if (!tabs.value.some(t => t.value === tab.value)) tab.value = 'span'
})
watch(tab, () => { query.value = '' })
function filter(attr: Attribute) {
  emit('filter', { service: props.row.service, source: tab.value === 'resource' ? 'resource' : 'span', attr })
}
</script>

<template>
  <header class="inspect-title">
    <div class="bar">
      <h2>{{ row.name || 'Без имени' }}</h2>
      <AppStatusBadge compact filled dot :variant="row.status === 'ERROR' ? 'error' : row.status === 'OK' ? 'success' : 'neutral'">
        {{ row.status }}
      </AppStatusBadge>
    </div>
    <div class="bar subline">
      <span>{{ row.service || 'Сервис неизвестен' }}</span>
      <span>{{ row.kind }}</span><span>+{{ duration(row.offset) }}</span>
      <span class="bar timing">
        <span><Timer :size="13" /> {{ duration(row.elapsed) }}</span>
        <AppCopyButton :value="permalink" label="Скопировать ссылку на спан" copied-label="Ссылка скопирована" />
      </span>
    </div>
  </header>
  <div class="inspect-nav">
    <AppTabList v-model="tab" :tabs="tabs" label="Детали спана" density="compact">
      <template #tab="{ tab: item }">
        {{ item.label }}
        <span v-if="item.value === 'events'" class="tab-count">{{ row.events?.length }}</span>
        <span v-if="item.value === 'links'" class="tab-count">{{ row.links?.length }}</span>
      </template>
    </AppTabList>
    <AppButton class="key-toggle" compact variant="secondary" :aria-pressed="keys" @click="keys = !keys">
      <Braces :size="15" /> Ключи
    </AppButton>
  </div>
  <div id="span-data" role="tabpanel" :aria-labelledby="'tab-' + tab">
    <AppSearch v-if="tab === 'span' || tab === 'resource'" v-model="query" class="attribute-search"
      label="Поиск атрибутов" placeholder="Ключ или значение">
      <template #icon><Search :size="15" /></template>
    </AppSearch>
    <template v-if="tab === 'span'">
      <div v-if="row.status === 'ERROR' || row.problem" class="evidence" :class="{ failed: row.status === 'ERROR' }">
        <CircleAlert :size="17" />
        <div>
          <strong>{{ row.problem || 'Статус спана ERROR' }}</strong>
          <div v-if="row.status !== 'ERROR'">Статус спана {{ row.status }}. Не входит в счётчик ERROR.</div>
          <button v-if="exception" class="text-button jump" @click="tab = 'events'">
            {{ exception.attributes.find(a => a.key === 'exception.type')?.value || exception.name }}
            · {{ offset(row.start, exception.time) }} <ChevronRight :size="14" />
          </button>
          <button v-if="failedChild" class="text-button jump" @click="$emit('select', failedChild)">
            Дочерний спан с ERROR · {{ failedChild.name || failedChild.id }} <ChevronRight :size="14" />
          </button>
        </div>
      </div>
      <Attributes :attrs="row.attributes" :keys="keys" :query="query" :filterable="!!row.service" @filter="filter" />
      <details class="section">
        <summary><ChevronRight class="caret" :size="15" /> Span ID <code class="hint">{{ row.id }}</code></summary>
        <AppTable compact summary fixed label="Идентификаторы и время спана">
          <tr>
            <th scope="row">Span ID</th>
            <td><span class="field-value"><code>{{ row.id }}</code><AppCopyButton :value="row.id" label="Скопировать Span ID" copied-label="Скопировано" /></span></td>
          </tr>
          <tr v-if="row.parent">
            <th scope="row">Родитель</th>
            <td>
              <button v-if="parent" class="text-button" @click="$emit('select', parent)">{{ parent.name }} ({{ parent.id }})</button>
              <span v-else>{{ row.parent }} отсутствует</span>
            </td>
          </tr>
          <tr><th scope="row">Начало</th><td>{{ row.start }} нс Unix</td></tr>
          <tr><th scope="row">Конец</th><td>{{ row.end }} нс Unix</td></tr>
        </AppTable>
      </details>
    </template>
    <template v-else-if="tab === 'resource'">
      <Attributes :attrs="trace.resources[row.resource]" :keys="keys" :query="query" resource :filterable="!!row.service" @filter="filter" />
      <template v-if="scope.name || scope.version || scope.attributes.length">
        <div class="caption">Instrumentation Scope · {{ scope.name }} {{ scope.version }}</div>
        <Attributes v-if="scope.attributes.length" :attrs="scope.attributes" :keys="keys" :query="query" />
      </template>
    </template>
    <template v-else-if="tab === 'events'">
      <section v-for="(item, i) in row.events" :key="i">
        <div class="caption">{{ item.name || 'Событие' }} · {{ offset(row.start, item.time) }} от начала спана</div>
        <Attributes :attrs="item.attributes" :keys="keys" query="" />
      </section>
    </template>
    <template v-else>
      <section v-for="(link, i) in row.links" :key="i">
        <div class="caption"><a :href="'#/' + link.trace + '/' + link.span">{{ link.trace }} / {{ link.span }}</a></div>
        <Attributes v-if="link.attributes.length" :attrs="link.attributes" :keys="keys" query="" />
      </section>
    </template>
  </div>
</template>
