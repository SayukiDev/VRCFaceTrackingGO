<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCard, NCollapseTransition, NIcon, NSwitch, NText } from 'naive-ui'
import { ChevronDown20Regular } from '@vicons/fluent'
import { GetCalibration, GetMutations, SetMutationActive } from '@go/app/app'
import type * as mixer from '@go/internal/mixer'
import type * as service from '@go/internal/service'
import CalibrationDialog from '../components/CalibrationDialog.vue'
import MutationComponent from '../components/MutationComponent.vue'
import { Events, useBackendState } from '../composables/useBackend'
import { useMutationText } from '../i18n'

const { t } = useI18n()
const { mutationName, mutationDescription } = useMutationText()

// The calibration stage's card also opens the dialog its poses are
// recorded in; this is the only way in.
const CALIBRATION = 'Calibration'
const calibration = useBackendState<service.CalibrationState | null>(GetCalibration, Events.calibration, null)
const showCalibration = ref(false)
const calibrationStatus = computed(() => {
  const c = calibration.value
  if (!c?.moduleId) return t('calibration.noModule')
  const status = t('calibration.status', { n: c.poses.filter((p) => p.recorded).length, total: c.poses.length })
  return `${status} · ${c.moduleName}`
})

const mutations = ref<mixer.StageState[]>([])

// load refreshes the stages in place. NCollapseTransition hands its content
// to its inner transition as a stable slot, which does not re-render when
// the stage objects are replaced, so a refreshed list would only show after
// collapsing and expanding the card again.
async function load() {
  const fresh = await GetMutations()
  const same =
    fresh.length === mutations.value.length && fresh.every((s, i) => s.name === mutations.value[i].name)
  if (!same) {
    mutations.value = fresh
    return
  }
  fresh.forEach((s, i) => Object.assign(mutations.value[i], s))
}
load()

const expanded = ref(new Set<string>())

function toggle(name: string) {
  if (!expanded.value.delete(name)) expanded.value.add(name)
}

function setActive(m: mixer.StageState, v: boolean) {
  m.active = v
  void SetMutationActive(m.name, v)
}
</script>

<template>
  <div class="cards">
    <n-card v-for="m in mutations" :key="m.name" size="small">
      <div class="row">
        <div class="summary" @click="toggle(m.name)">
          <n-icon class="chevron" :class="{ open: expanded.has(m.name) }" size="18"><chevron-down20-regular /></n-icon>
          <div class="info">
            <div class="name">{{ mutationName(m.name) }}</div>
            <n-text depth="3" class="desc">{{ mutationDescription(m.name, m.description) }}</n-text>
          </div>
        </div>
        <n-switch :value="m.active" @update:value="(v: boolean) => setActive(m, v)" />
      </div>
      <n-collapse-transition :show="expanded.has(m.name)">
        <div class="details">
          <div v-if="m.name === CALIBRATION" class="calibration">
            <n-text depth="3" class="status">{{ calibrationStatus }}</n-text>
            <n-button size="small" type="primary" secondary @click="showCalibration = true">
              {{ t('calibration.open') }}
            </n-button>
          </div>
          <mutation-component v-for="c in m.components" :key="c.name" :mutation="m.name" :component="c" @changed="load" />
        </div>
      </n-collapse-transition>
    </n-card>
    <calibration-dialog :show="showCalibration" :state="calibration" @close="showCalibration = false" />
  </div>
</template>

<style scoped>
.cards {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.row {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 4px 8px;
}
.summary {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 16px;
  cursor: pointer;
}
.chevron {
  flex-shrink: 0;
  transition: transform 0.2s;
  transform: rotate(-90deg);
}
.chevron.open {
  transform: rotate(0deg);
}
.info {
  flex: 1;
  min-width: 0;
}
.name {
  font-size: var(--md-sys-typescale-title-medium-size);
  line-height: var(--md-sys-typescale-title-medium-line-height);
  font-weight: var(--md-sys-typescale-title-medium-weight);
  letter-spacing: var(--md-sys-typescale-title-medium-tracking);
}
.desc {
  display: block;
  font-size: var(--md-sys-typescale-body-medium-size);
  line-height: var(--md-sys-typescale-body-medium-line-height);
}
.details {
  padding: 8px 8px 0;
}
.calibration {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 10px 20px;
  margin: 1px 0;
  border-radius: 4px;
  background: var(--md-sys-color-surface-container);
}
.calibration .status {
  flex: 1;
  min-width: 0;
}
</style>
