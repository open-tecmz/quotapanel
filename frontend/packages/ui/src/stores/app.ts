import { defineStore } from 'pinia'
import { ref } from 'vue'
import { main, type UserInfo } from '../api/call'
import { i18n } from '../plugins/i18n'
import type { LocaleCode } from '../locales'

export type { UserInfo }

export type ThemeKind = 'light' | 'dark'

const THEME_STORAGE_KEY = 'theme'

// 缓存只用于首屏防闪烁（index.html 有同样的同步判断）；持久值以 config.json 为准。
const readCachedTheme = (): ThemeKind | null => {
  try {
    const cached = localStorage.getItem(THEME_STORAGE_KEY)
    return cached === 'dark' || cached === 'light' ? cached : null
  } catch {
    return null
  }
}

const cacheTheme = (theme: ThemeKind) => {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, theme)
  } catch {
    // 缓存失败不影响主题生效
  }
}

// 用户没选过主题时跟随系统深浅色。
const systemTheme = (): ThemeKind => {
  try {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  } catch {
    return 'light'
  }
}

const applyTheme = (theme: ThemeKind) => {
  document.documentElement.classList.toggle('dark', theme === 'dark')
}

export const useAppStore = defineStore('app', () => {
  const locale = ref<LocaleCode>('zh')
  // 在组件 setup 阶段（挂载前）就同步定好主题，避免首帧闪白 / 闪黑。
  const initialTheme = readCachedTheme() || systemTheme()
  const isDark = ref(initialTheme === 'dark')
  applyTheme(initialTheme)
  const userInfo = ref<UserInfo | null>(null)

  const loadUserInfo = async () => {
    try {
      const info = await main.Call('setting.getUserInfo')
      userInfo.value = info.id > 0 ? info : null
    } catch {
      userInfo.value = null
    }
  }

  const t = (key: string, params?: Record<string, unknown>) => i18n.global.t(key, params || {})

  const setLocale = async (nextLocale: LocaleCode) => {
    locale.value = nextLocale
    i18n.global.locale.value = nextLocale
    try {
      await main.Call('setting.setLocale', { locale: nextLocale })
    } catch (error) {
      console.error('Failed to save locale setting:', error)
    }
  }

  const setTheme = async (nextIsDark: boolean) => {
    const theme: ThemeKind = nextIsDark ? 'dark' : 'light'
    isDark.value = nextIsDark
    applyTheme(theme)
    cacheTheme(theme)
    try {
      await main.Call('setting.setTheme', { theme })
    } catch (error) {
      console.error('Failed to save theme setting:', error)
    }
  }

  const initSettings = async () => {
    // config.json 是主题的持久来源：缓存被清理或缺失时用它兜底，并回填缓存。
    try {
      const saved = await main.Call('setting.getTheme')
      if (saved === 'dark' || saved === 'light') {
        isDark.value = saved === 'dark'
        applyTheme(saved)
        cacheTheme(saved)
      }
    } catch (error) {
      console.error('Failed to load theme setting:', error)
    }
    try {
      const localeVal = await main.Call('setting.getLocale')
      if (localeVal) {
        const loc = localeVal as LocaleCode
        locale.value = loc
        i18n.global.locale.value = loc
      }
    } catch (error) {
      console.error('Failed to load settings:', error)
    }
  }

  return {
    locale,
    isDark,
    userInfo,
    setLocale,
    setTheme,
    t,
    initSettings,
    loadUserInfo,
  }
})
