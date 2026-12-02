<template>
  <div class="setting-view">
    <div class="view-header">
      <PageHeader :title="t('settings.title')">
        <template #icon><Settings class="w-5 h-5 text-primary-500" aria-hidden="true" /></template>
      </PageHeader>
    </div>
    <div class="view-body">
      <div class="setting-card">
        <div class="setting-row">
          <Languages class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.language') }}</div>
            <div class="row-desc">{{ t('settings.languageDesc') }}</div>
          </div>
          <div class="row-action">
            <a-radio-group :value="appStore.locale" button-style="solid" @change="onLocaleChange">
              <a-radio-button value="zh">中文</a-radio-button>
              <a-radio-button value="en">English</a-radio-button>
              <a-radio-button value="ru">Русский</a-radio-button>
            </a-radio-group>
          </div>
        </div>
        <div class="setting-row">
          <Moon class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.theme.title') }}</div>
            <div class="row-desc">{{ t('settings.theme.desc') }}</div>
          </div>
          <div class="row-action">
            <a-radio-group :value="appStore.isDark ? 'dark' : 'light'" button-style="solid" @change="onThemeChange">
              <a-radio-button value="light">{{ t('settings.theme.light') }}</a-radio-button>
              <a-radio-button value="dark">{{ t('settings.theme.dark') }}</a-radio-button>
            </a-radio-group>
          </div>
        </div>
        <div class="setting-row">
          <Power class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.autoStart.title') }}</div>
            <div class="row-desc">{{ t('settings.autoStart.desc') }}</div>
          </div>
          <a-switch :checked="autoStart" @change="doAutoStart" />
        </div>
        <div class="setting-row">
          <X class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.closeBehavior.title') }}</div>
            <div class="row-desc">{{ t('settings.closeBehavior.desc') }}</div>
          </div>
          <div class="row-action">
            <a-radio-group :value="closeAction" button-style="solid" @change="onCloseActionChange">
              <a-radio-button value="">{{ t('settings.closeBehavior.ask') }}</a-radio-button>
              <a-radio-button value="quit">{{ t('settings.closeBehavior.quit') }}</a-radio-button>
              <a-radio-button value="hide">{{ t('settings.closeBehavior.hide') }}</a-radio-button>
            </a-radio-group>
          </div>
        </div>
        <div v-if="!dataRootIsDefault" class="setting-row">
          <FolderOpen class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.dataRoot.title') }}</div>
            <div class="row-desc">{{ t('settings.dataRoot.desc') }}</div>
            <div class="data-path" :title="dataRoot">{{ dataRoot }}</div>
          </div>
          <a-button @click="doOpenDataDir">{{ t('settings.dataRoot.open') }}</a-button>
        </div>
        <div class="setting-row">
          <RefreshCw class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.version.title') }}</div>
            <div class="row-desc">{{ t('settings.version.currentVersion') }}：{{ appVersion || '-' }}</div>
            <div v-if="updateState?.state === 'downloading'" class="version-message">
              {{ t('settings.version.backgroundDownloading', { progress: updateState?.progress || 0 }) }}
            </div>
            <div v-else-if="updateState?.state === 'ready'" class="version-message">
              {{ t('settings.version.updateReady') }}
            </div>
            <div v-else-if="updateState?.state === 'available'" class="version-message">
              {{ t('settings.version.newVersion', { version: updateState?.latestVersion || '' }) }}
            </div>
            <div v-else-if="versionMessage" class="version-message">{{ versionMessage }}</div>
          </div>
          <a-button v-if="updateState?.state === 'ready'" type="primary" @click="doShowUpdateModal">
            {{ t('settings.version.restartAndUpdate') }}
          </a-button>
          <a-button
            v-else-if="updateState?.state === 'available' && updateState?.asset"
            type="primary"
            @click="doDownloadUpdate"
          >
            {{ t('settings.version.downloadUpdate') }}
          </a-button>
          <a-button v-else-if="updateState?.state === 'available'" @click="doOpenDownloadPage">
            {{ t('settings.version.updateAvailable') }}
          </a-button>
          <a-button :loading="checkingVersion" @click="doCheckVersion">{{
            t('settings.version.checkUpdate')
          }}</a-button>
        </div>
      </div>
      <div class="setting-card about-card">
        <div class="about-copy">
          <div class="row-label">QuotaPanel</div>
          <div class="row-desc">{{ t('quota.nav.account') }} · {{ appVersion || '-' }}</div>
        </div>
        <a-button v-if="feedbackUrl" type="primary" @click="showFeedback = true">
          <div class="inline-flex items-center gap-1">
            <MessageSquare class="w-4 h-4" aria-hidden="true" />
            {{ t('settings.feedback') }}
          </div>
        </a-button>
      </div>
    </div>

    <FeedbackModal v-model:open="showFeedback" :url="feedbackUrl" />
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import type { RadioChangeEvent } from 'ant-design-vue'
import { Languages, FolderOpen, MessageSquare, Moon, Power, RefreshCw, Settings, X } from 'lucide-vue-next'
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { BrowserOpenURL } from '@quotapanel/ui/wailsjs/runtime/runtime'
import FeedbackModal from '@quotapanel/ui/src/components/FeedbackModal.vue'
import PageHeader from '@quotapanel/ui/src/components/PageHeader.vue'
import { useAppStore } from '@quotapanel/ui/src/stores/app'
import type { LocaleCode } from '@quotapanel/ui/src/locales'
import { testActionSet, testActionUnset } from '@quotapanel/ui/src/utils/test'
import {
  bindUpdateEvents,
  checkUpdateOnly,
  checkVersionAndPrompt,
  downloadUpdate,
  showUpdateModal,
  updateStore,
} from '@quotapanel/ui/src/utils/version'
import { main } from '../api/main'

const { t } = useI18n()
const appStore = useAppStore()
const router = useRouter()
const autoStart = ref(false)
const closeAction = ref('')
const appVersion = ref('')
const checkingVersion = ref(false)
const versionMessage = ref('')
const feedbackUrl = ref('')
const dataRoot = ref('')
const dataRootIsDefault = ref(true)
const showFeedback = ref(false)
const updateState = computed(() => updateStore.state)

async function loadSettings() {
  try {
    const cfg = await main.Call('setting.getAppConfig')
    appVersion.value = String(cfg?.version || '')
    feedbackUrl.value = String(cfg?.feedbackUrl || '')
    dataRoot.value = String(cfg?.dataRoot || '')
    dataRootIsDefault.value = cfg?.dataRootIsDefault !== false
    autoStart.value = Boolean(await main.Call('setting.getAutoStartEnabled'))
    closeAction.value = String((await main.Call('setting.getCloseAction')) || '')
  } catch (error) {
    message.error(String(error))
  }
}

async function doLocale(locale: LocaleCode) {
  await appStore.setLocale(locale)
}

async function doTheme(dark: boolean) {
  await appStore.setTheme(dark)
}

function onLocaleChange(event: RadioChangeEvent) {
  doLocale(event.target.value as LocaleCode)
}

function onThemeChange(event: RadioChangeEvent) {
  doTheme(event.target.value === 'dark')
}

function onCloseActionChange(event: RadioChangeEvent) {
  doCloseAction(String(event.target.value))
}

async function doAutoStart(value: boolean) {
  try {
    await main.Call('setting.setAutoStartEnabled', { enabled: value })
    autoStart.value = value
  } catch (error) {
    message.error(String(error))
  }
}

async function doCloseAction(action: string) {
  try {
    await main.Call('setting.setCloseAction', { action })
    closeAction.value = action
  } catch (error) {
    message.error(String(error))
  }
}

async function doOpenDataDir() {
  try {
    await main.Call('setting.openDataDir')
  } catch (error) {
    message.error(String(error))
  }
}

async function doCheckVersion() {
  checkingVersion.value = true
  versionMessage.value = ''
  try {
    await checkVersionAndPrompt({ showLatestMessage: true, showErrorMessage: true })
    const state = updateStore.state
    if (state?.state === 'up-to-date') {
      versionMessage.value = t('settings.version.latestVersion')
    } else if (state?.state === 'available' || state?.state === 'ready') {
      versionMessage.value = t('settings.version.newVersion', {
        version: state.latestVersion,
      })
    }
  } catch (error) {
    versionMessage.value = `${t('settings.version.checkFailed')}：${String(error)}`
  } finally {
    checkingVersion.value = false
  }
}

function doDownloadUpdate() {
  downloadUpdate().catch((error: unknown) => {
    message.error(String(error))
  })
}

function doShowUpdateModal() {
  showUpdateModal()
}

function doOpenDownloadPage() {
  const url = updateStore.state?.release?.url || 'https://open.tecmz.com/quotapanel'
  BrowserOpenURL(url)
}

onMounted(async () => {
  await loadSettings()
  bindUpdateEvents()
  testActionSet('QuotaSetting.getState', () => ({
    locale: appStore.locale,
    dark: appStore.isDark,
    autoStart: autoStart.value,
    closeAction: closeAction.value,
    version: appVersion.value,
  }))
  testActionSet('QuotaSetting.getThemeStyles', () => {
    const read = (selector: string, property: keyof CSSStyleDeclaration) => {
      const element = document.querySelector(selector)
      return element ? getComputedStyle(element)[property] : ''
    }
    return {
      htmlDark: document.documentElement.classList.contains('dark'),
      body: read('body', 'backgroundColor'),
      setting: read('.setting-view', 'backgroundColor'),
      card: read('.setting-card', 'backgroundColor'),
      sidebar: read('.app-sidebar', 'backgroundColor'),
    }
  })
  testActionSet('QuotaSetting.setLocale', (params: unknown) =>
    doLocale((params as { locale: LocaleCode }).locale)
  )
  testActionSet('QuotaSetting.setTheme', (params: unknown) => doTheme((params as { dark: boolean }).dark))
  testActionSet('QuotaSetting.setCloseAction', (params: unknown) =>
    doCloseAction((params as { action: string }).action)
  )
  testActionSet('QuotaSetting.getFeedback', () => ({ url: feedbackUrl.value, open: showFeedback.value }))
  testActionSet('QuotaSetting.getDataRoot', () => ({
    path: dataRoot.value,
    isDefault: dataRootIsDefault.value,
  }))
  testActionSet('QuotaSetting.getUpdateState', () => updateStore.state)
  testActionSet('QuotaSetting.openUpdateModal', () => {
    showUpdateModal()
    return true
  })
  testActionSet('QuotaSetting.checkUpdate', async () => checkUpdateOnly('latest'))
  testActionSet('QuotaSetting.openFeedback', () => {
    showFeedback.value = true
    return true
  })
  testActionSet('QuotaSetting.closeFeedback', () => {
    showFeedback.value = false
    return true
  })

  // ── 截图 prepare / cleanup（截取前准备、截图后清理）────────────────────
  testActionSet('setting.prepare', async () => {
    if (router.currentRoute.value.path !== '/quota/setting') {
      await router.push('/quota/setting')
    }
    await nextTick()
    return true
  })
  testActionSet('setting.cleanup', async () => {
    await nextTick()
    return true
  })
})

onUnmounted(() => {
  testActionUnset([
    'QuotaSetting.getState',
    'QuotaSetting.getThemeStyles',
    'QuotaSetting.setLocale',
    'QuotaSetting.setTheme',
    'QuotaSetting.setCloseAction',
    'QuotaSetting.getFeedback',
    'QuotaSetting.getDataRoot',
    'QuotaSetting.getUpdateState',
    'QuotaSetting.openUpdateModal',
    'QuotaSetting.checkUpdate',
    'QuotaSetting.openFeedback',
    'QuotaSetting.closeFeedback',
    'setting.prepare',
    'setting.cleanup',
  ])
})
</script>

<style scoped>
.setting-view {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: #f2f2f7;
}
.view-header {
  flex-shrink: 0;
  padding: 10px 16px;
  background: #fff;
  border-bottom: 1px solid #e5e5ea;
}
.view-body {
  min-height: 0;
  overflow-y: auto;
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.setting-card {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 12px;
  padding: 4px 16px;
}
.setting-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 16px 0;
  border-bottom: 1px solid #f3f4f6;
}
.setting-row:last-child {
  border-bottom: 0;
}
.row-copy {
  min-width: 0;
  flex: 1;
}
.row-label {
  font-size: 13px;
  font-weight: 600;
  color: #1f2937;
}
.row-desc,
.version-message {
  font-size: 11px;
  color: #6b7280;
  margin-top: 2px;
}
.data-path {
  font-size: 11px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  color: #374151;
  margin-top: 4px;
  word-break: break-all;
}
.row-action {
  display: flex;
  gap: 6px;
  flex-shrink: 0;
}
.about-card {
  padding: 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.about-copy {
  min-width: 0;
}
:global(.dark .setting-view) {
  background: var(--token-surface);
}
:global(.dark .view-header),
:global(.dark .setting-card) {
  background: var(--token-panel);
  border-color: #374151;
}
:global(.dark .setting-row) {
  border-color: #374151;
}
:global(.dark .row-label) {
  color: #f9fafb;
}
:global(.dark .row-desc),
:global(.dark .version-message) {
  color: #9ca3af;
}
:global(.dark .data-path) {
  color: #d1d5db;
}
</style>
