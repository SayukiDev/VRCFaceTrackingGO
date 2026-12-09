import { ref } from 'vue'
import { GetDebugEnabled, SetDebugEnabled } from '@go/app/app'

// Shared by the settings switch, the navigation entry and the debug page.
const debugEnabled = ref(false)
GetDebugEnabled().then((v) => (debugEnabled.value = v))

async function setDebugEnabled(v: boolean) {
  await SetDebugEnabled(v)
  debugEnabled.value = v
}

export function useDebug() {
  return { debugEnabled, setDebugEnabled }
}
