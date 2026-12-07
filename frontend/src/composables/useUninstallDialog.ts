import { h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NCheckbox, useDialog } from 'naive-ui'

/**
 * Returns a function that asks before uninstalling: it shows `body` with a
 * checkbox for also deleting the stored module data (off by default) and
 * calls `onConfirm` with the choice when the user goes ahead.
 */
export function useUninstallDialog() {
  const dialog = useDialog()
  const { t } = useI18n()

  return function confirm(body: string, onConfirm: (deleteData: boolean) => void) {
    const deleteData = ref(false)
    dialog.warning({
      title: t('modules.uninstall'),
      content: () =>
        h('div', [
          h('p', body),
          h(
            NCheckbox,
            { checked: deleteData.value, 'onUpdate:checked': (v: boolean) => (deleteData.value = v) },
            () => t('modules.deleteData'),
          ),
        ]),
      positiveText: t('modules.uninstall'),
      negativeText: t('modules.cancel'),
      onPositiveClick: () => onConfirm(deleteData.value),
    })
  }
}
