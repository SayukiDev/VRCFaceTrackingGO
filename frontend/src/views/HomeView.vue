<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NText, NAlert, NButton, NIcon } from 'naive-ui'
import { PlugConnected24Regular, Person24Regular, ArrowSync24Regular } from '@vicons/fluent'
import { GetModules, GetOscStatus, GetAvatar, GetParameterStats, GetTrackingKeep, ReloadModules } from '@go/app/app'
import type * as router from '@go/internal/router'
import type * as service from '@go/internal/service'
import { Mode as OscMode } from '@go/internal/osc'
import type * as oscquery from '@go/internal/oscquery'
import type * as sender from '@go/internal/sender'
import { OutputMode } from '@go/internal/sender'
import { Events, useBackendState, useEvent } from '../composables/useBackend'
import InfoCard from '../components/InfoCard.vue'
import ModuleCard from '../components/ModuleCard.vue'
import TrackingAssignment from '../components/TrackingAssignment.vue'

const { t } = useI18n()
const modules = useBackendState<router.ModuleInfo[]>(GetModules, Events.modules, [])
const osc = useBackendState<service.OscStatus | null>(GetOscStatus, Events.oscStats, null)
const avatar = useBackendState<oscquery.AvatarInfo | null>(GetAvatar, Events.avatar, null)
const stats = useBackendState<sender.ParameterStats | null>(GetParameterStats, Events.parameters, null)
const keep = useBackendState<boolean>(GetTrackingKeep, Events.keep, false)

// Modules that are running but have not delivered new data for a while.
const stale = computed(() => modules.value.filter((m) => m.stale))
// reloading: a reload is in flight (cleared by the next module list update).
const reloading = ref(false)
useEvent(Events.modules, () => (reloading.value = false))

async function reload() {
  reloading.value = true
  await ReloadModules()
}
</script>

<template>
  <div class="stack">
    <n-alert v-if="stale.length > 0" :title="t('home.staleTitle')" type="warning">
      <div class="tip">
        <span>{{ t('home.staleBody', { names: stale.map((m) => m.name).join(', ') }) }}</span>
        <n-button type="primary" size="small" :loading="reloading" @click="reload">
          <template #icon><n-icon><arrow-sync24-regular /></n-icon></template>
          {{ t('modules.reload') }}
        </n-button>
      </div>
    </n-alert>

    <module-card v-for="m in modules" :key="m.id" :module="m" :keep="keep" />

    <tracking-assignment />

    <n-alert v-if="modules.length === 0" :title="t('home.noModulesTitle')" type="warning">
      <div class="tip">
        <span>{{ t('home.noModulesBody') }}</span>
        <n-button type="primary" size="small" :loading="reloading" @click="reload">
          <template #icon><n-icon><arrow-sync24-regular /></n-icon></template>
          {{ t('modules.reload') }}
        </n-button>
      </div>
    </n-alert>

    <info-card :icon="PlugConnected24Regular">
      <div class="subtitle">{{ t('home.oscStatus') }}</div>
      <div v-if="osc?.connected && osc?.listenPort"><n-text depth="3">{{ t('home.listeningOn', { port: osc?.listenPort }) }}</n-text></div>
      <div><n-text depth="3">{{ t('home.sendingOn', { port: osc?.sendPort }) }}</n-text></div>
      <template #aside>
        <div><n-text depth="3">{{ t('home.msgsIn', { n: osc?.messagesIn ?? 0 }) }}</n-text></div>
        <div><n-text depth="3">{{ t('home.msgsOut', { n: osc?.messagesOut ?? 0 }) }}</n-text></div>
      </template>
    </info-card>

    <info-card :icon="Person24Regular">
      <div class="subtitle">{{ t('home.avatarStatus') }}</div>
      <div v-if="osc?.mode === OscMode.ModeOSC">
        <n-text depth="3">{{ t(osc.output.native ? 'home.noAvatarDetectionNative' : 'home.noAvatarDetection') }}</n-text>
      </div>
      <template v-else>
        <div><n-text depth="3">{{ avatar?.name || t('home.detecting') }}</n-text></div>
        <div><n-text depth="3">{{ avatar?.id || t('home.detecting') }}</n-text></div>
      </template>
      <!-- Native output sends no avatar parameters, so their count says nothing. -->
      <template v-if="osc?.output.native" #aside>
        <div><n-text depth="3">{{ t('home.nativeOutput') }}</n-text></div>
        <div>
          <n-text depth="3">{{ t(osc.output.eye ? 'home.nativeEyeOn' : 'home.nativeEyeOff') }}</n-text>
          <n-text depth="3"> · </n-text>
          <n-text depth="3">{{ t(osc.output.face ? 'home.nativeFaceOn' : 'home.nativeFaceOff') }}</n-text>
        </div>
        <div v-if="!osc.output.nativeDetected">
          <span class="dot" /><n-text depth="3">{{ t('home.nativeUndetected') }}</n-text>
        </div>
        <div v-else-if="!osc.output.nativeSupported">
          <span class="dot" /><n-text depth="3">{{ t('home.nativeUnsupported') }}</n-text>
        </div>
      </template>
      <template v-else #aside>
        <div><n-text depth="3">{{ t('home.parameters', { n: stats?.count ?? 0 }) }}</n-text></div>
        <!-- Automatic falls back to the parameters until VRChat says more. -->
        <div v-if="osc?.output.mode === OutputMode.OutputAuto && !osc.output.nativeDetected">
          <n-text depth="3">{{ t('home.nativeUndetected') }}</n-text>
        </div>
        <div v-if="(stats?.deprecated ?? 0) > 0">
          <span class="dot" /><n-text depth="3">{{ t('home.legacyParameters', { n: stats?.deprecated }) }}</n-text>
        </div>
      </template>
    </info-card>
  </div>
</template>

<style scoped>
.tip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.subtitle {
  font-size: var(--md-sys-typescale-title-medium-size);
  line-height: var(--md-sys-typescale-title-medium-line-height);
  font-weight: var(--md-sys-typescale-title-medium-weight);
  letter-spacing: var(--md-sys-typescale-title-medium-tracking);
  margin-bottom: 4px;
}
.dot {
  display: inline-block;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--md-sys-color-warning);
  margin-right: 5px;
}
</style>
