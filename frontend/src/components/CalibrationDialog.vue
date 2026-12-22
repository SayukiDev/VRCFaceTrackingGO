<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NCheckbox, NIcon, NInputNumber, NModal, NScrollbar, NText, useDialog, useMessage } from 'naive-ui'
import { Checkmark20Regular } from '@vicons/fluent'
import {
  CancelCalibrationCapture,
  ClearCalibrationPose,
  ResetCalibration,
  SetCalibrationCountdown,
  SetCalibrationSound,
  StartCalibrationCapture,
} from '@go/app/app'
import type * as service from '@go/internal/service'

// The dialog where poses are recorded. The page owns the state (it also
// shows a summary of it) and passes it in; progress arrives through it.
const props = defineProps<{ show: boolean; state: service.CalibrationState | null }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const message = useMessage()
const dialog = useDialog()

const NEUTRAL = 'neutral'

const poses = computed(() => props.state?.poses ?? [])

// The list is grouped by what a pose mainly corrects; a smile also teaches
// the eyes but belongs with the mouth.
const groups = computed(() => {
  const of = (p: service.CalibrationPose) => {
    if (p.regions.length === 0) return 'base'
    if (p.regions.includes('mouth')) return 'mouth'
    return p.regions.includes('eyes') ? 'eyes' : 'brows'
  }
  return ['base', 'mouth', 'eyes', 'brows']
    .map((id) => ({ id, poses: poses.value.filter((p) => of(p) === id) }))
    .filter((g) => g.poses.length > 0)
})

const selectedId = ref(NEUTRAL)
const selected = computed(() => poses.value.find((p) => p.id === selectedId.value))

const busy = computed(() => !!props.state && props.state.phase !== 'idle')
const hasNeutral = computed(() => poses.value.some((p) => p.id === NEUTRAL && p.recorded))
const needsNeutral = computed(() => selectedId.value !== NEUTRAL && !hasNeutral.value)
const canRecord = computed(() => !!props.state?.tracking && !needsNeutral.value && !busy.value)

function poseName(id: string) {
  return t(`calibration.poses.${id}.name`)
}

// Opening starts at the first pose still to record.
watch(
  () => props.show,
  (show) => {
    if (show) selectedId.value = poses.value.find((p) => !p.recorded)?.id ?? NEUTRAL
  },
)

// A recording that ends by itself was saved; one the user stopped was not.
let stopped = false
watch(
  () => props.state,
  (now, before) => {
    if (!now || !before || before.phase === 'idle' || now.phase !== 'idle') return
    const saved = !stopped && now.moduleId === before.moduleId && now.poses.some((p) => p.id === before.pose && p.recorded)
    stopped = false
    if (saved && props.show) message.success(t('calibration.saved', { name: poseName(before.pose) }))
  },
)

async function record() {
  stopped = false
  try {
    await StartCalibrationCapture(selectedId.value)
  } catch (e) {
    message.error(String(e))
  }
}

function cancel() {
  stopped = true
  void CancelCalibrationCapture()
}

async function clear() {
  try {
    await ClearCalibrationPose(selectedId.value)
  } catch (e) {
    message.error(String(e))
  }
}

function resetAll() {
  dialog.warning({
    title: t('calibration.resetTitle'),
    content: t('calibration.resetConfirm', { name: props.state?.moduleName ?? '' }),
    positiveText: t('calibration.resetAll'),
    negativeText: t('calibration.cancel'),
    onPositiveClick: async () => {
      try {
        await ResetCalibration()
      } catch (e) {
        message.error(String(e))
      }
    },
  })
}

// The sounds (a tick per countdown second, one at the start and one when a
// pose is saved) are played by the backend: the web view cannot be relied
// on for audio.
function setSound(v: boolean) {
  void SetCalibrationSound(v)
}

function setCountdown(v: number | null) {
  void SetCalibrationCountdown(Math.round(v ?? 0))
}

function close() {
  if (busy.value) cancel()
  emit('close')
}
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    :title="t('calibration.title')"
    :mask-closable="!busy"
    style="width: 900px; max-width: calc(100vw - 48px)"
    @update:show="(v: boolean) => !v && close()"
  >
    <template v-if="state?.moduleId" #header-extra>
      <n-text depth="3">{{ t('calibration.module', { name: state.moduleName }) }}</n-text>
    </template>

    <n-text depth="3" class="intro">{{ t('calibration.intro') }}</n-text>
    <n-alert v-if="!state?.moduleId" type="warning" :show-icon="false" class="notice">
      {{ t('calibration.noModule') }}
    </n-alert>
    <n-alert v-else-if="!state.tracking" type="warning" :show-icon="false" class="notice">
      {{ t('calibration.notTracking') }}
    </n-alert>

    <div class="body">
      <div class="list">
        <n-scrollbar>
          <div class="list-content">
            <template v-for="g in groups" :key="g.id">
              <n-text depth="3" class="group">{{ t(`calibration.groups.${g.id}`) }}</n-text>
              <button
                v-for="p in g.poses"
                :key="p.id"
                type="button"
                class="pose"
                :class="{ selected: p.id === selectedId }"
                :disabled="busy"
                @click="selectedId = p.id"
              >
                <span class="pose-label">{{ poseName(p.id) }}</span>
                <n-icon v-if="p.recorded" size="18" class="done"><checkmark20-regular /></n-icon>
              </button>
            </template>
          </div>
        </n-scrollbar>
      </div>

      <div v-if="selected" class="detail">
        <div class="pose-name">{{ poseName(selected.id) }}</div>
        <n-text depth="3" class="guide">{{ t(`calibration.poses.${selected.id}.guide`) }}</n-text>

        <div class="stage">
          <template v-if="state?.phase === 'countdown'">
            <div class="count">{{ state.remaining }}</div>
            <n-text depth="3">{{ t('calibration.getReady') }}</n-text>
          </template>
          <div v-else-if="state?.phase === 'recording'" class="recording">{{ t('calibration.recording') }}</div>
          <n-text v-else-if="needsNeutral" depth="3">{{ t('calibration.neutralFirst') }}</n-text>
          <div v-else-if="selected.recorded" class="recorded">
            <n-icon size="20"><checkmark20-regular /></n-icon>
            {{ t('calibration.recorded') }}
          </div>
          <n-text v-else depth="3">{{ t('calibration.notRecorded') }}</n-text>
        </div>

        <div class="actions">
          <n-button v-if="busy" @click="cancel">{{ t('calibration.cancel') }}</n-button>
          <n-button v-else type="primary" :disabled="!canRecord" @click="record">
            {{ selected.recorded ? t('calibration.rerecord') : t('calibration.record') }}
          </n-button>
          <n-button quaternary :disabled="busy || !selected.recorded" @click="clear">
            {{ t('calibration.clear') }}
          </n-button>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="footer">
        <span>{{ t('calibration.countdown') }}</span>
        <n-input-number
          :value="state?.countdownSec ?? 0"
          :min="0"
          :max="10"
          :precision="0"
          :disabled="busy"
          size="small"
          class="countdown"
          @update:value="setCountdown"
        >
          <template #suffix>{{ t('calibration.seconds') }}</template>
        </n-input-number>
        <n-checkbox :checked="state?.sound ?? false" :disabled="busy" @update:checked="setSound">{{ t('calibration.sound') }}</n-checkbox>
        <div class="spacer" />
        <n-button quaternary type="error" :disabled="busy || !poses.some((p) => p.recorded)" @click="resetAll">
          {{ t('calibration.resetAll') }}
        </n-button>
        <n-button @click="close">{{ t('calibration.close') }}</n-button>
      </div>
    </template>
  </n-modal>
</template>

<style scoped>
.intro {
  display: block;
  font-size: var(--md-sys-typescale-body-medium-size);
  line-height: var(--md-sys-typescale-body-medium-line-height);
}
.notice {
  margin-top: 12px;
}
.body {
  display: flex;
  gap: 16px;
  margin-top: 16px;
  height: 420px;
}
.list {
  flex: none;
  width: 260px;
  min-height: 0;
  overflow: hidden;
  border-radius: 12px;
  background: var(--md-sys-color-surface-container);
}
.list-content {
  display: flex;
  flex-direction: column;
  padding: 8px;
}
.group {
  padding: 8px 12px 4px;
  font-size: 12px;
}
.pose {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  border: 0;
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.pose:hover:not(:disabled) {
  background: var(--md-sys-color-surface-container-high);
}
.pose.selected {
  background: var(--md-sys-color-secondary-container);
  color: var(--md-sys-color-on-secondary-container);
}
.pose:disabled {
  cursor: default;
}
.pose:disabled:not(.selected) {
  opacity: 0.5;
}
.pose-label {
  flex: 1;
  min-width: 0;
}
.done {
  flex: none;
  color: var(--md-sys-color-primary);
}
.pose.selected .done {
  color: inherit;
}
.detail {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.pose-name {
  font-size: var(--md-sys-typescale-title-medium-size);
  line-height: var(--md-sys-typescale-title-medium-line-height);
  font-weight: var(--md-sys-typescale-title-medium-weight);
}
.guide {
  display: block;
  line-height: 1.6;
}
.stage {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border-radius: 12px;
  background: var(--md-sys-color-surface-container);
  text-align: center;
}
.count {
  font-size: 96px;
  line-height: 1;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--md-sys-color-primary);
}
.recording {
  font-size: var(--md-sys-typescale-title-medium-size);
  font-weight: 600;
  color: var(--md-sys-color-error);
}
.recorded {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--md-sys-color-primary);
}
.actions {
  display: flex;
  gap: 8px;
}
.footer {
  display: flex;
  align-items: center;
  gap: 12px;
}
.countdown {
  width: 120px;
}
.spacer {
  flex: 1;
}
</style>
