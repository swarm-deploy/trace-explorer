<script setup lang="ts">
import { computed } from 'vue'
import { AppCopyButton, AppTable } from '@swarm-deploy/uikit'
import { ChevronRight, ListFilter } from '@lucide/vue'
import type { Attribute } from './api'
import { groups } from './semconv'

const props = defineProps<{
  attrs: Attribute[]
  keys: boolean
  query: string
  resource?: boolean
  filterable?: boolean
}>()
defineEmits<{ filter: [attr: Attribute] }>()
const sections = computed(() => groups(props.attrs, !!props.resource, props.query))
</script>

<template>
  <details v-for="(section, i) of sections" :key="section.title" class="section"
    :open="!!query || keys || i === 0 || !['Соединение', 'Прочие атрибуты', 'Telemetry SDK', 'Хост'].includes(section.title)">
    <summary>
      <ChevronRight class="caret" :size="15" />
      {{ section.title }}
      <span class="hint group-hint">{{ section.summary || section.rows.length }}</span>
    </summary>
    <AppTable compact fixed summary :label="section.title" :table-class="keys ? 'fields original' : 'fields'">
      <tr v-for="(attr, j) in section.rows" :key="j">
        <th scope="row" :title="attr.key">{{ keys ? attr.key : attr.label }}</th>
        <td>
          <div class="bar field-value">
            <span :class="{ muted: attr.value === '[redacted]' }">{{ attr.value === '[redacted]' ? 'Скрыто' : attr.value }}</span>
            <template v-if="attr.value !== '[redacted]'">
              <AppCopyButton :value="attr.value" :label="'Скопировать ' + attr.key" copied-label="Скопировано" />
              <button v-if="filterable && attr.filter" class="text-button find" type="button"
                :aria-label="'Найти трейсы по ' + attr.key" title="Найти трейсы с этим значением" @click="$emit('filter', attr)">
                <ListFilter :size="15" />
              </button>
            </template>
          </div>
        </td>
      </tr>
    </AppTable>
  </details>
  <p v-if="!sections.length" class="empty">{{ query ? 'Совпадений нет' : 'Нет доступных атрибутов' }}</p>
</template>
