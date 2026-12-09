<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NEmpty, NIcon, NInput, NSpace, NSwitch, NTab, NTabs, NTag, NText, NVirtualList, useMessage } from 'naive-ui'
import { Record24Regular, Search24Regular, Stop24Regular } from '@vicons/fluent'
import { GetDebugFrame, GetDebugInfo, StartDebugRecording, StopDebugRecording } from '@go/app/app'
import * as sender from '@go/internal/sender'
import { useDebug } from '../composables/useDebug'

const { t } = useI18n()
const message = useMessage()
const { debugEnabled } = useDebug()

const pollMs = 100
const rowHeight = 40

// The tracking data is what the modules deliver (after the tracking
// settings); the sent parameters are what goes out to VRChat.
type Tab = 'tracking' | 'sent'
const tab = ref<Tab>('tracking')

const info = shallowRef(new sender.DebugInfo())
const trackingValues = shallowRef<number[]>([])
const sentValues = shallowRef<any[]>([])
const values = computed<any[]>(() => (tab.value === 'tracking' ? trackingValues.value : sentValues.value))
// Messages per second of each row, refreshed about once a second.
const rates = shallowRef<number[]>([])
const recording = ref(new sender.RecordingStatus())

// Rows that went negative at least once get a bar centred on zero.
const bipolarSets: Record<Tab, Set<number>> = { tracking: new Set(), sent: new Set() }
const bipolar = computed(() => bipolarSets[tab.value])
let rateBase: { at: number; generation: number; sends: number[] } | null = null
// Set while this page asked for the stop, so only a stop from elsewhere
// (the time limit) is announced on its own.
let stopping = false

function applyFrame(f: sender.DebugFrame) {
  const now = performance.now()
  if (!rateBase || rateBase.generation !== f.generation) {
    rateBase = { at: now, generation: f.generation, sends: f.sends }
    rates.value = []
    bipolarSets.sent.clear()
  } else if (now - rateBase.at >= 1000) {
    const seconds = (now - rateBase.at) / 1000
    const base = rateBase.sends
    rates.value = f.sends.map((n, i) => (n - (base[i] ?? 0)) / seconds)
    rateBase = { at: now, generation: f.generation, sends: f.sends }
  }
  f.tracking.forEach((v, i) => {
    if (v < 0) bipolarSets.tracking.add(i)
  })
  f.values.forEach((v, i) => {
    if (typeof v === 'number' && v < 0) bipolarSets.sent.add(i)
  })
  trackingValues.value = f.tracking
  sentValues.value = f.values

  if (recording.value.active && !f.recording.active && !stopping) announce(f.recording, 'debug.limit')
  recording.value = f.recording
}

let busy = false
async function poll() {
  if (busy || !debugEnabled.value) return
  busy = true
  try {
    const f = await GetDebugFrame()
    if (f.generation !== info.value.generation) info.value = await GetDebugInfo()
    // A frame of another generation does not line up with the rows.
    if (f.generation === info.value.generation) applyFrame(f)
  } catch {
    // The next poll tries again.
  } finally {
    busy = false
  }
}
void poll()
const timer = window.setInterval(poll, pollMs)
onBeforeUnmount(() => window.clearInterval(timer))

const search = ref('')
const sendingOnly = ref(false)

interface Row {
  key: number
  name: string
  address: string
  native: boolean
  deprecated: boolean
}

const allRows = computed<Row[]>(() =>
  tab.value === 'tracking'
    ? info.value.tracking.map((name, key) => ({ key, name, address: name, native: false, deprecated: false }))
    : info.value.parameters.map((p, key) => ({ key, ...p })),
)

const rows = computed(() => {
  const q = search.value.trim().toLowerCase()
  const sending = tab.value === 'sent' && sendingOnly.value
  return allRows.value.filter((r) => {
    if (q && !r.name.toLowerCase().includes(q) && !r.address.toLowerCase().includes(q)) return false
    return !sending || (rates.value[r.key] ?? 0) > 0
  })
})

function formatValue(v: any): string {
  if (v === null || v === undefined) return '—'
  if (typeof v === 'number') return v.toFixed(3)
  if (typeof v === 'object') return Object.values(v).map((n) => (typeof n === 'number' ? n.toFixed(1) : String(n))).join(', ')
  return String(v)
}

// The bar of a number: from the left edge, or from the centre for rows
// that take negative values.
function barStyle(i: number, v: number) {
  const n = Math.min(1, Math.abs(v))
  if (!bipolar.value.has(i)) return { left: '0', width: `${n * 100}%` }
  return v < 0 ? { right: '50%', width: `${n * 50}%` } : { left: '50%', width: `${n * 50}%` }
}

function formatRate(i: number): string {
  const r = rates.value[i] ?? 0
  return r > 0 ? t('debug.perSecond', { n: r < 10 ? r.toFixed(1) : Math.round(r) }) : ''
}

function fileName(path: string) {
  return path.split(/[\\/]/).pop() ?? path
}

function formatSize(bytes: number) {
  return bytes < 1024 * 1024 ? `${(bytes / 1024).toFixed(0)} KB` : `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function formatTime(seconds: number) {
  const s = Math.floor(seconds)
  return `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`
}

const recordingText = computed(() => {
  const r = recording.value
  if (!r.active) return ''
  return t('debug.recording', { time: formatTime(r.seconds), frames: r.frames.toLocaleString(), size: formatSize(r.bytes) })
})

// Reports how a recording ended.
function announce(r: sender.RecordingStatus, key: string) {
  if (r.error) {
    message.error(t('debug.failed', { error: r.error }), { duration: 8000 })
    return
  }
  message.success(t(key, { name: fileName(r.path), frames: r.frames.toLocaleString() }), { duration: 6000 })
  if (r.dropped > 0) message.warning(t('debug.dropped', { n: r.dropped.toLocaleString() }), { duration: 8000 })
}

async function startRecording() {
  try {
    const name = await StartDebugRecording()
    if (!name) message.info(t('debug.cancelled'))
    else void poll()
  } catch (e) {
    message.error(String(e))
  }
}

async function stopRecording() {
  stopping = true
  try {
    const r = await StopDebugRecording()
    recording.value = r
    announce(r, 'debug.saved')
  } catch (e) {
    message.error(String(e))
  } finally {
    stopping = false
  }
}
</script>

<template>
  <div class="debug">
    <n-empty v-if="!debugEnabled" class="off" :description="t('debug.disabledBody')">
      <template #icon><span /></template>
    </n-empty>
    <template v-else>
      <Teleport defer to="#page-actions">
        <n-space align="center">
          <n-text v-if="recording.active" class="rec"><span class="rec-dot" />{{ recordingText }}</n-text>
          <n-button v-if="recording.active" type="error" @click="stopRecording">
            <template #icon><n-icon><stop24-regular /></n-icon></template>
            {{ t('debug.stop') }}
          </n-button>
          <n-button v-else @click="startRecording">
            <template #icon><n-icon><record24-regular /></n-icon></template>
            {{ t('debug.record') }}
          </n-button>
        </n-space>
      </Teleport>

      <div class="toolbar">
        <n-tabs v-model:value="tab" type="segment" size="small" class="tabs">
          <n-tab name="tracking">{{ t('debug.tabTracking') }}</n-tab>
          <n-tab name="sent">{{ t('debug.tabSent') }}</n-tab>
        </n-tabs>
        <n-input v-model:value="search" clearable :placeholder="t('debug.search')" class="search">
          <template #prefix><n-icon><search24-regular /></n-icon></template>
        </n-input>
        <label v-if="tab === 'sent'" class="only">
          <n-switch v-model:value="sendingOnly" />
          <span>{{ t('debug.sendingOnly') }}</span>
        </label>
        <n-text depth="3" class="count">{{ t('debug.count', { shown: rows.length, total: allRows.length }) }}</n-text>
      </div>

      <div class="table">
        <div class="row head">
          <div class="name">{{ t(tab === 'tracking' ? 'debug.nameTracking' : 'debug.name') }}</div>
          <div class="value">{{ t('debug.value') }}</div>
          <div v-if="tab === 'sent'" class="rate">{{ t('debug.rate') }}</div>
        </div>
        <n-virtual-list :key="tab" class="list" :items="rows" :item-size="rowHeight" key-field="key">
          <template #default="{ item }">
            <div class="row" :class="{ idle: values[item.key] == null }" :style="{ height: rowHeight + 'px' }">
              <div class="name" :title="item.address">
                <span class="label">{{ item.name }}</span>
                <n-tag v-if="item.native" size="small" :bordered="false">{{ t('debug.native') }}</n-tag>
                <n-tag v-else-if="item.deprecated" size="small" :bordered="false" type="warning">{{ t('debug.legacy') }}</n-tag>
              </div>
              <div class="value">
                <template v-if="typeof values[item.key] === 'number'">
                  <div class="bar" :class="{ bipolar: bipolar.has(item.key) }">
                    <div class="fill" :style="barStyle(item.key, values[item.key])" />
                  </div>
                  <span class="num">{{ formatValue(values[item.key]) }}</span>
                </template>
                <template v-else-if="typeof values[item.key] === 'boolean'">
                  <span class="bool" :class="{ on: values[item.key] }" />
                  <span class="num">{{ values[item.key] }}</span>
                </template>
                <span v-else class="num wide">{{ formatValue(values[item.key]) }}</span>
              </div>
              <div v-if="tab === 'sent'" class="rate">{{ formatRate(item.key) }}</div>
            </div>
          </template>
        </n-virtual-list>
      </div>
    </template>
  </div>
</template>

<style scoped>
.debug {
  display: flex;
  flex-direction: column;
  height: 100%;
  gap: 12px;
}
.off {
  margin: auto;
}
.toolbar {
  flex: none;
  display: flex;
  align-items: center;
  gap: 20px;
}
.tabs {
  flex: none;
  width: 300px;
}
.search {
  max-width: 320px;
}
.only {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
  white-space: nowrap;
}
.count {
  margin-left: auto;
  white-space: nowrap;
}
.rec {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-variant-numeric: tabular-nums;
}
.rec-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--md-sys-color-error);
  animation: blink 1.2s ease-in-out infinite;
}
@keyframes blink {
  50% {
    opacity: 0.25;
  }
}
.table {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  background: var(--md-sys-color-surface-container);
  overflow: hidden;
}
.list {
  flex: 1;
  min-height: 0;
}
.row {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 0 16px;
  box-sizing: border-box;
  border-bottom: 1px solid var(--md-sys-color-outline-variant);
}
.row.head {
  flex: none;
  height: 36px;
  color: var(--md-sys-color-on-surface-variant);
  font-size: var(--md-sys-typescale-label-medium-size);
  letter-spacing: var(--md-sys-typescale-label-medium-tracking);
  /* Lines up with the rows next to the list's scrollbar. */
  padding-right: 21px;
}
.row.idle .value,
.row.idle .label {
  opacity: 0.5;
}
.name {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}
.label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  user-select: text;
}
.value {
  flex: none;
  width: 300px;
  display: flex;
  align-items: center;
  gap: 12px;
}
.bar {
  position: relative;
  flex: 1;
  height: 6px;
  border-radius: 3px;
  background: var(--md-sys-color-surface-container-highest);
  overflow: hidden;
}
.bar.bipolar::after {
  content: '';
  position: absolute;
  left: 50%;
  top: 0;
  bottom: 0;
  width: 1px;
  background: var(--md-sys-color-outline);
}
.fill {
  position: absolute;
  top: 0;
  bottom: 0;
  background: var(--md-sys-color-primary);
}
.bool {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  box-sizing: border-box;
  border: 2px solid var(--md-sys-color-outline);
}
.bool.on {
  border-color: var(--md-sys-color-primary);
  background: var(--md-sys-color-primary);
}
.num {
  flex: none;
  width: 56px;
  text-align: right;
  font: 13px/1 Consolas, 'Cascadia Mono', monospace;
  font-variant-numeric: tabular-nums;
}
.bool + .num {
  text-align: left;
}
.num.wide {
  flex: 1;
  width: auto;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rate {
  flex: none;
  width: 72px;
  text-align: right;
  color: var(--md-sys-color-on-surface-variant);
  font-size: var(--md-sys-typescale-body-small-size);
  font-variant-numeric: tabular-nums;
}
</style>
