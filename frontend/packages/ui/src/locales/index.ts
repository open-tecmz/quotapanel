import coreZh from './core/zh'
import coreEn from './core/en'
import coreRu from './core/ru'
import processesZh from './modules/processes/zh'
import processesEn from './modules/processes/en'
import processesRu from './modules/processes/ru'
import settingsZh from './modules/settings/zh'
import settingsEn from './modules/settings/en'
import settingsRu from './modules/settings/ru'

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
