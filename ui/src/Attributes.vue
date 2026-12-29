<script setup lang="ts">
import { computed } from 'vue'
import { AppButton, AppCopyButton, AppTable, AppTableEmpty } from '@swarm-deploy/uikit'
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
    <AppTable compact summary fixed :label="section.title">
      <template #colgroup>
        <colgroup><col :class="{ 'key-column': keys }" /><col /></colgroup>
      </template>
      <tr v-for="(attr, j) in section.rows" :key="j">
        <th scope="row" :title="attr.key">
          <code v-if="keys || attr.label === attr.key"><template v-for="(part, n) in attr.key.split('.')" :key="n">
            <template v-if="n">.<wbr></template>{{ part }}
          </template></code>
          <template v-else>{{ attr.label }}</template>
        </th>
        <td>
          <div class="field-value">
            <span :class="{ muted: attr.value === '[redacted]' }">{{ attr.value === '[redacted]' ? 'Скрыто' : attr.value }}</span>
            <span v-if="attr.value !== '[redacted]'" class="field-actions">
              <AppCopyButton :value="attr.value" :label="'Скопировать ' + attr.key" copied-label="Скопировано" />
              <AppButton v-if="filterable && attr.filter" compact icon-only variant="ghost"
                :aria-label="'Найти трейсы по ' + attr.key" title="Найти трейсы с этим значением" @click="$emit('filter', attr)">
                <ListFilter :size="15" />
              </AppButton>
            </span>
          </div>
        </td>
      </tr>
    </AppTable>
  </details>
  <AppTableEmpty v-if="!sections.length" :message="query ? 'Совпадений нет' : 'Нет доступных атрибутов'" />
</template>
