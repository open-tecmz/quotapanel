import coreZh from './core/zh'
import coreEn from './core/en'
import coreRu from './core/ru'
import processesZh from './modules/processes/zh'
import processesEn from './modules/processes/en'
import processesRu from './modules/processes/ru'
import settingsZh from './modules/settings/zh'
import settingsEn from './modules/settings/en'
import settingsRu from './modules/settings/ru'

// localeCodes 是界面支持的语言列表：新增语言时在这里加一项，
// 并补齐 backend/base/i18n/locales 下对应的语言文件。
export const localeCodes = ['zh', 'en', 'ru'] as const

export type LocaleCode = (typeof localeCodes)[number]

export const messages = {
  zh: {
    ...coreZh,
    ...processesZh,
    ...settingsZh,
  },
  en: {
    ...coreEn,
    ...processesEn,
    ...settingsEn,
  },
  ru: {
    ...coreRu,
    ...processesRu,
    ...settingsRu,
  },
}
