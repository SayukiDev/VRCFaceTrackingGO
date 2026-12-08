<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NInputNumber, NModal, NSelect, NSwitch, NText, useMessage } from 'naive-ui'
import { GetModuleSettings, SetModuleSettings } from '@go/app/app'
import type * as adapter from '@go/pkg/module/adapter'
import { useLocale } from '../i18n'

// What the dialog edits: a module or a driver and the settings it declares.
export interface SettingsTarget {
  id: string
  name: string
  settings: adapter.Setting[]
  // A driver's settings are shared by its modules.
  driver?: boolean
}

// A dialog with the settings of one module or driver as a form. Nothing is
// stored until Save; the module only gets the values the next time it is
// loaded. target is null while the dialog is closed.
const props = defineProps<{ target: SettingsTarget | null }>()
// close asks the page to clear target. saved fires after the values were
// stored, so the page can ask for a reload.
const emit = defineEmits<{ close: []; saved: [] }>()

const { t } = useI18n()
const message = useMessage()
const { current } = useLocale()

const show = ref(false)
// The target stays on screen while the dialog fades out.
const shown = ref<SettingsTarget | null>(null)
const values = ref<{ [key: string]: any }>({})
const loading = ref(false)

// text picks the current language of a label the module provided.
function text(labels: { [locale: string]: string | undefined } | undefined, fallback: string) {
  return labels?.[current.value] || labels?.en || fallback
}

function options(s: adapter.Setting) {
  return (s.options ?? []).map((o) => ({ label: text(o.label, o.value), value: o.value }))
}

watch(
  () => props.target,
  async (target) => {
    show.value = !!target
    if (!target) return
    shown.value = target
    values.value = {}
    loading.value = true
    try {
      values.value = { ...(await GetModuleSettings(target.id)) }
    } catch (e) {
      message.error(String(e))
      emit('close')
    } finally {
      loading.value = false
    }
  },
)

// save stores every value and closes. The host keeps what is valid: an
// unusable value becomes the default and a number is moved into its range.
async function save() {
  if (!shown.value) return false
  try {
    await SetModuleSettings(shown.value.id, values.value)
  } catch (e) {
    message.error(String(e))
    return false
  }
  emit('saved')
  emit('close')
  return true
}
</script>

<template>
  <n-modal
    :show="show"
    preset="dialog"
    :show-icon="false"
    :title="t('modules.settingsTitle', { name: shown?.name ?? '' })"
    :positive-text="t('modules.save')"
    :negative-text="t('modules.cancel')"
    :positive-button-props="{ disabled: loading }"
    style="width: 560px"
    @positive-click="save"
    @negative-click="emit('close')"
    @close="emit('close')"
    @mask-click="emit('close')"
    @esc="emit('close')"
  >
    <div class="settings">
      <n-text depth="3" class="hint">
        {{ shown?.driver ? t('modules.driverSettingsHint') : t('modules.settingsHint') }}
      </n-text>
      <div v-for="s in shown?.settings ?? []" :key="s.key" class="setting">
        <div class="label">
          <div>{{ text(s.label, s.key) }}</div>
          <n-text v-if="text(s.description, '')" depth="3" class="hint">{{ text(s.description, '') }}</n-text>
        </div>
        <div class="control">
          <n-switch v-if="s.type === 'bool'" v-model:value="values[s.key]" :disabled="loading" />
          <n-input-number
            v-else-if="s.type === 'int' || s.type === 'float'"
            v-model:value="values[s.key]"
            :min="s.min ?? undefined"
            :max="s.max ?? undefined"
            :precision="s.type === 'int' ? 0 : undefined"
            :show-button="s.type === 'int'"
            :disabled="loading"
          />
          <n-select v-else-if="s.type === 'enum'" v-model:value="values[s.key]" :options="options(s)" :disabled="loading" />
          <n-input v-else v-model:value="values[s.key]" :disabled="loading" />
        </div>
      </div>
    </div>
  </n-modal>
</template>

<style scoped>
.settings {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-top: 4px;
}
.settings > .hint {
  margin-bottom: 8px;
}
.setting {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 8px 0;
}
.label {
  flex: 1;
  min-width: 0;
}
.hint {
  display: block;
  font-size: 12px;
}
.control {
  flex: none;
  width: 220px;
  display: flex;
  justify-content: flex-end;
}
.control :deep(.n-input-number),
.control :deep(.n-select),
.control :deep(.n-input) {
  width: 100%;
}
</style>
