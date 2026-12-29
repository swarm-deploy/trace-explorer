<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { AppButton, AppPanel, AppPagination, AppStatusBadge, AppTable, AppTabList } from '@swarm-deploy/uikit'
import { ArrowLeft, ChevronLeft, ChevronRight } from '@lucide/vue'
import type { Trace, Filter } from './api'
import { duration, timeline, type Row } from './timeline'
import Inspector from './Inspector.vue'

const props = defineProps<{ id: string; spanId?: string; trace: Trace }>()
defineEmits<{ filter: [filter: Filter] }>()
const model = timeline(props.trace)
const mode = ref('all')
const tabs = [
  { value: 'all', label: 'Все спаны · ' + model.ordered.length, id: 'all', panelId: 'rows' },
  { value: 'path', label: 'Диагностика', disabled: !model.path.size, id: 'path', panelId: 'rows' },
]
const showTree = ref(false)
const rows = computed(() => mode.value === 'all' ? model.ordered : model.ordered.filter(r => model.path.has(r.id)))
const chosen = computed(() => props.spanId ? model.byId.get(props.spanId) : model.initial)
const current = computed(() => chosen.value ?? model.initial)
const index = computed(() => rows.value.findIndex(row => row.id === current.value.id))
const page = ref(0)
const list = ref<HTMLElement>()
const size = 200
const colors = new Map([...new Set(model.ordered.map(r => r.service))].map((s, i) => [s, 'var(--service-' + i % 6 + ')']))
const permalink = computed(() => location.href.split('#')[0] + '#/' + props.id + '/' + current.value.id)
const failedChild = computed(() => model.children.get(current.value.id)?.find(r => r.status === 'ERROR' && !r.cycle))

watch(current, row => {
  if (mode.value === 'path' && !model.path.has(row.id)) mode.value = 'all'
  showTree.value = false
})
watch(index, n => { page.value = Math.max(0, Math.floor(n / size)) }, { immediate: true })
function revealSelection() {
  const el = list.value
  const active = el?.querySelector<HTMLElement>('[aria-pressed="true"]')
  if (!el || !active || !el.clientHeight) return
  const y = active.getBoundingClientRect().top - el.getBoundingClientRect().top
  if (y < (el.querySelector('thead')?.clientHeight ?? 0) || y + active.clientHeight > el.clientHeight) {
    el.scrollTop += y - el.clientHeight / 2
  }
}
onMounted(revealSelection)
watch([current, mode, showTree], revealSelection, { flush: 'post' })
watch(page, () => { if (list.value) list.value.scrollTop = 0 })
function select(row: Row) {
  location.hash = '/' + props.id + '/' + row.id
  showTree.value = false
}
function changeMode(value: string) {
  mode.value = value
  page.value = Math.max(0, Math.floor(index.value / size))
  if (index.value < 0) select(model.initial)
}
const percent = (n: number) => model.length ? (100 * n / model.length) + '%' : '0%'
</script>

<template>
  <div class="page-title">
    <div class="bar heading"><h1>{{ model.root?.name || 'Трейс' }}</h1><span>{{ model.root?.service }}</span></div>
    <div class="bar totals">
      <strong>{{ duration(model.length) }}</strong>
      <span>Спаны · {{ model.ordered.length }}</span><span>Сервисы · {{ model.services }}</span>
      <AppStatusBadge v-if="model.errors" compact filled dot variant="error">{{ model.errors }} ERROR</AppStatusBadge>
    </div>
  </div>
  <p v-if="trace.completeness === 'PARTIAL'" role="status" class="warning">Источник вернул часть трейса.</p>
  <p v-if="trace.partialDetails" class="warning">Часть атрибутов, событий или связей скрыта либо пропущена.</p>
  <p v-if="!chosen" role="alert" class="warning">Запрошенный спан {{ spanId }} отсутствует. Показан другой спан.</p>
  <div class="trace-grid" :class="{ 'show-tree': showTree }">
    <AppPanel class="waterfall">
      <AppTabList :model-value="mode" :tabs="tabs" label="Вид трейса" density="compact" @update:model-value="changeMode">
        <template #tab="{ tab }">{{ tab.label }}</template>
      </AppTabList>
      <div id="rows" ref="list" role="tabpanel" :aria-labelledby="mode">
        <AppTable compact fixed label="Спаны трейса" table-class="span-table">
          <template #colgroup>
            <colgroup><col class="operation-column" /><col /><col class="duration-column" /></colgroup>
          </template>
          <template #head>
            <tr>
              <th>Операция</th>
              <th><span class="axis"><span>0</span><span>{{ duration(model.length) }}</span></span></th>
              <th>Время</th>
            </tr>
          </template>
          <tr v-for="r in rows.slice(page * size, (page + 1) * size)" :key="r.id"
            class="clickable" :class="{ selected: r.id === current.id }" :style="{ '--color': colors.get(r.service) }">
            <td>
              <button type="button" class="row-link span-row" :aria-pressed="r.id === current.id" @click="select(r)">
                <span class="operation" :style="{ paddingLeft: Math.min(r.depth, 6) * 10 + 'px' }">
                  <span class="op-title" :class="{ nested: r.depth }">{{ r.name || r.id }}</span>
                  <span class="subline bar">
                    <span class="svc">{{ r.service || 'Без сервиса' }}</span>
                    <AppStatusBadge v-if="r.status === 'ERROR'" compact filled variant="error">ERROR</AppStatusBadge>
                    <span v-else-if="r.problem" class="warning">{{ r.problem }}</span>
                    <span v-if="r.missingParent" class="warning">Нет родителя</span>
                    <span v-if="r.cycle" class="warning">Цикл</span>
                  </span>
                </span>
              </button>
            </td>
            <td class="timeline">
              <span class="track"><span :style="{ left: percent(r.offset), width: percent(r.elapsed) }"></span></span>
            </td>
            <td>{{ duration(r.elapsed) }}</td>
          </tr>
        </AppTable>
        <AppPagination v-if="rows.length > size" label="Страницы спанов" previous-label="Назад" next-label="Далее"
          :page-label="(page + 1) + ' / ' + Math.ceil(rows.length / size)" :has-next="(page + 1) * size < rows.length"
          :has-previous="page > 0" @previous="page--" @next="page++" />
      </div>
    </AppPanel>
    <AppPanel class="inspector">
      <div class="mobile-nav bar">
        <AppButton variant="ghost" compact @click="showTree = true"><ArrowLeft :size="15" />Спаны</AppButton>
        <AppButton variant="ghost" icon-only aria-label="Предыдущий спан" :disabled="index <= 0" @click="select(rows[index - 1])"><ChevronLeft :size="16" /></AppButton>
        <span>{{ index + 1 }} / {{ rows.length }}</span>
        <AppButton variant="ghost" icon-only aria-label="Следующий спан" :disabled="index + 1 >= rows.length" @click="select(rows[index + 1])"><ChevronRight :size="16" /></AppButton>
      </div>
      <Inspector :trace="trace" :row="current" :parent="model.byId.get(current.parent)" :failed-child="failedChild"
        :permalink="permalink" @filter="$emit('filter', $event)" @select="select" />
    </AppPanel>
  </div>
</template>
