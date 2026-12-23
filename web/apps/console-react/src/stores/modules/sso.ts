import { create } from 'zustand'
import { useSettingStore } from './setting'
import { ENTERPRISE_SYNC_FROM, type EnterpriseSyncFrom } from '@/constants/enterprise'

const SYNC_VALUE_KEY = 'sso_sync_from'

export type SyncValueState = {
  key: string
  setting_id: number
  value: EnterpriseSyncFrom
}

interface SsoState {
  syncValue: SyncValueState
  isLoading: boolean
  loadSyncSetting: () => Promise<void>
  saveSyncSetting: (value: string) => Promise<void>
}

const defaultSyncValue: SyncValueState = {
  key: SYNC_VALUE_KEY,
  setting_id: 0,
  value: ENTERPRISE_SYNC_FROM.DEFAULT,
}

// 共享在途请求：并发调用 loadSyncSetting 时复用同一个 Promise，
// 保证每个 await 方都等到 syncValue 真正写入，而不是提前拿到默认值 0。
let pendingLoad: Promise<void> | null = null

export const useSsoStore = create<SsoState>((set, get) => ({
  syncValue: defaultSyncValue,
  isLoading: false,

  loadSyncSetting() {
    // 已有在途请求时直接复用，保证并发调用方都等到 syncValue 写入完成，
    // 避免 await 提前 resolve 拿到默认的 0。
    if (pendingLoad) return pendingLoad

    set({ isLoading: true })
    pendingLoad = (async () => {
      try {
        const settingStore = useSettingStore.getState()
        const value = await settingStore.get(SYNC_VALUE_KEY) as SyncValueState | undefined
        set({
          syncValue: value || defaultSyncValue,
        })
      } finally {
        set({ isLoading: false })
        pendingLoad = null
      }
    })()
    return pendingLoad
  },

  async saveSyncSetting(value: string) {
    const settingStore = useSettingStore.getState()
    const syncValue = get().syncValue
    const data = await settingStore.save(syncValue.setting_id, {
      value,
      key: SYNC_VALUE_KEY,
    })
    set({
      syncValue: data as SyncValueState,
    })
  },
}))

// Selector hooks
export const useIsSsoSync = () =>
  useSsoStore((state) => state.syncValue.value !== ENTERPRISE_SYNC_FROM.DEFAULT)

export const useSyncValue = () =>
  useSsoStore((state) => state.syncValue)