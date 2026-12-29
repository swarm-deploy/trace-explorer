<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { AppButton, AppCopyButton, AppNotice } from '@swarm-deploy/uikit'
import { Workflow, ChevronRight } from '@lucide/vue'
import { message, request, type Filter, type Trace } from './api'
import SearchView from './SearchView.vue'
import TraceView from './TraceView.vue'

const hash = ref(location.hash)
const route = computed(() => /^#\/([a-f0-9]{32})(?:\/([a-f0-9]{16}))?$/i.exec(hash.value))
const id = computed(() => route.value?.[1].toLowerCase())
const span = computed(() => route.value?.[2]?.toLowerCase())
const trace = shallowRef<Trace>()
const error = ref('')
const similar = ref<Filter>()
const searched = ref(!id.value)
const retry = ref(0)
const sync = () => { hash.value = location.hash }
onMounted(() => window.addEventListener('hashchange', sync))
onUnmounted(() => window.removeEventListener('hashchange', sync))

watch([id, retry], async ([next], _, cleanup) => {
  error.value = ''
  trace.value = undefined
  if (!next) {
    searched.value = true
    return
  }
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const data = await request<Trace>('traces/' + next, controller.signal)
    if (!controller.signal.aborted) trace.value = data
  } catch (e) {
    if (!controller.signal.aborted) error.value = message(e)
  }
}, { immediate: true })

function find(filter: Filter) {
  similar.value = filter
  location.hash = ''
}
</script>

<template>
  <header class="top">
    <nav class="bar" aria-label="Навигация">
      <a class="brand" href="#/"><Workflow :size="21" />Trace Explorer</a>
      <template v-if="id">
        <a class="back" href="#/">Трейсы</a><ChevronRight :size="14" class="crumb" />
        <code>{{ id.slice(0, 6) }}…{{ id.slice(-4) }}</code>
        <AppCopyButton :value="id" label="Скопировать Trace ID" copied-label="Скопировано" />
      </template>
    </nav>
  </header>
  <main>
    <div v-if="searched" v-show="!id"><SearchView :similar="similar" /></div>
    <template v-if="id">
      <AppNotice v-if="error" role="alert">
        {{ error }} <AppButton compact variant="secondary" @click="retry++">Повторить</AppButton>
      </AppNotice>
      <TraceView v-else-if="trace" :key="id" :trace="trace" :id="id" :span-id="span" @filter="find" />
      <p v-else role="status">Загрузка трейса…</p>
    </template>
  </main>
</template>
