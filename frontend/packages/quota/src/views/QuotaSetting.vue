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
            <div v-if="visibleUpdateState?.state === 'downloading'" class="version-message">
              {{ t('settings.version.backgroundDownloading', { progress: visibleUpdateState?.progress || 0 }) }}
            </div>
            <div v-else-if="visibleUpdateState?.state === 'ready'" class="version-message">
              {{ t('settings.version.updateReady') }}
            </div>
            <div v-else-if="visibleUpdateState?.state === 'available'" class="version-message version-banner">
              {{ t('settings.version.newVersion', { version: visibleUpdateState?.latestVersion || '' }) }}
            </div>
            <div v-else-if="visibleVersionMessage" class="version-message">{{ visibleVersionMessage }}</div>
          </div>
          <a-button v-if="visibleUpdateState?.state === 'ready'" type="primary" @click="doShowUpdateModal">
            {{ t('settings.version.restartAndUpdate') }}
          </a-button>
          <a-button
            v-else-if="visibleUpdateState?.state === 'available' && visibleUpdateState?.asset"
            type="primary"
            @click="doDownloadUpdate"
          >
            {{ t('settings.version.downloadUpdate') }}
          </a-button>
          <a-button v-else-if="visibleUpdateState?.state === 'available'" @click="doOpenDownloadPage">
            {{ t('settings.version.updateAvailable') }}
          </a-button>
          <a-button :loading="checkingVersion" @click="doCheckVersion">{{
            t('settings.version.checkUpdate')
          }}</a-button>
        </div>
        <div class="setting-row setting-row-wrap">
          <Download class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.version.channel') }}</div>
            <div class="row-desc">{{ t('settings.version.channelDesc') }}</div>
            <div v-if="showSkippedVersion" class="version-message skip-notice">
              {{ t('settings.version.skipDone', { version: updateStore.skippedVersion }) }}
            </div>
          </div>
          <div class="row-action">
            <a-radio-group :value="updateChannel" button-style="solid" @change="onChannelChange">
              <a-radio-button value="off">{{ t('settings.version.channelOff') }}</a-radio-button>
              <a-radio-button value="stable">{{ t('settings.version.channelStable') }}</a-radio-button>
              <a-radio-button value="beta">{{ t('settings.version.channelBeta') }}</a-radio-button>
              <a-radio-button value="latest">{{ t('settings.version.channelLatest') }}</a-radio-button>
            </a-radio-group>
          </div>
        </div>
      </div>
      <div class="setting-card">
        <div class="setting-row">
          <Bell class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.alert.title') }}</div>
            <div class="row-desc">{{ t('settings.alert.desc') }}</div>
          </div>
          <a-switch :checked="alertForm.enabled" @change="onAlertEnabledChange" />
        </div>
        <div class="setting-row setting-row-wrap">
          <Webhook class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.alert.url') }}</div>
            <a-input
              v-model:value="alertForm.url"
              class="alert-url"
              :placeholder="t('settings.alert.urlPlaceholder')"
              allow-clear
              @blur="doSaveAlert"
              @press-enter="doSaveAlert"
            />
            <div class="row-desc">{{ t('settings.alert.urlHint') }}</div>
            <div v-if="alertUrlMissing" class="alert-warning">{{ t('settings.alert.urlRequired') }}</div>
          </div>
          <a-button type="primary" :loading="testingAlert" @click="doTestAlert">
            {{ t('settings.alert.test') }}
          </a-button>
        </div>
        <div class="setting-row setting-row-wrap">
          <Gauge class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.alert.threshold') }}</div>
            <div class="row-desc">{{ t('settings.alert.testHint') }}</div>
          </div>
          <div class="row-action">
            <a-radio-group :value="alertForm.threshold" button-style="solid" @change="onAlertThresholdChange">
              <a-radio-button value="warning">{{ t('settings.alert.thresholdWarning') }}</a-radio-button>
              <a-radio-button value="exceeded">{{ t('settings.alert.thresholdExceeded') }}</a-radio-button>
            </a-radio-group>
          </div>
        </div>
        <div class="setting-row setting-row-wrap">
          <FileJson class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.alert.contentType') }}</div>
            <div class="row-desc">{{ t('settings.alert.contentTypeHint') }}</div>
          </div>
          <div class="row-action">
            <a-radio-group :value="alertForm.contentType" button-style="solid" @change="onAlertContentTypeChange">
              <a-radio-button value="application/json">JSON</a-radio-button>
              <a-radio-button value="text/plain">text/plain</a-radio-button>
            </a-radio-group>
          </div>
        </div>
        <div class="setting-row setting-row-wrap">
          <CodeXml class="w-4 h-4 text-primary-500" aria-hidden="true" />
          <div class="row-copy">
            <div class="row-label">{{ t('settings.alert.body') }}</div>
            <div class="row-desc alert-body-hint">{{ t('settings.alert.bodyHint', bodyHintParams) }}</div>
            <a-textarea
              v-model:value="alertForm.body"
              class="alert-body"
              :auto-size="{ minRows: 2, maxRows: 5 }"
              :placeholder="t('settings.alert.bodyPlaceholder')"
              @blur="doSaveAlert"
            />
          </div>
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
import {
  Bell,
  CodeXml,
  Download,
  FileJson,
  FolderOpen,
  Gauge,
  Languages,
  MessageSquare,
  Moon,
  Power,
  RefreshCw,
  Settings,
  Webhook,
  X,
} from 'lucide-vue-next'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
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
  isVersionAtLeast,
  setUpdateChannel,
  showUpdateModal,
  skipUpdateVersion,
  updateStore,
  type UpdateChannel,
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
// 手动检查写入 versionMessage 时记录对应版本，跳过后据此隐藏同一版本的提示。
const versionMessageVersion = ref('')
const feedbackUrl = ref('')
const dataRoot = ref('')
const dataRootIsDefault = ref(true)
const showFeedback = ref(false)
const updateChannel = ref<UpdateChannel>('latest')

// 自动检查命中「已跳过」的版本时后端仍可能返回 available；
// 这里按 skippedVersion 过滤，设置页不再显示「发现新版本」横幅。
const visibleUpdateState = computed(() => {
  const state = updateStore.state
  if (!state) return null
  if (state.state === 'available' && updateStore.skippedVersion && state.latestVersion === updateStore.skippedVersion) {
    return null
  }
  return state
})

// 已安装到该版本后，「已跳过版本 X」的提示就没意义了。
const showSkippedVersion = computed(
  () => Boolean(updateStore.skippedVersion) && !isVersionAtLeast(appVersion.value, updateStore.skippedVersion)
)

// 手动检查写入的提示若正指向刚被跳过的版本，就不再显示（例如先手动检查再点「跳过此版本」）。
const visibleVersionMessage = computed(() => {
  if (!versionMessage.value) return ''
  if (
    versionMessageVersion.value &&
    updateStore.skippedVersion &&
    updateStore.skippedVersion === versionMessageVersion.value
  ) {
    return ''
  }
  return versionMessage.value
})

// vue-i18n 会把 {account} 等当插值吞掉，传同名参数让占位符按字面量显示。
const bodyHintParams = {
  account: '{account}',
  provider: '{provider}',
  window: '{window}',
  status: '{status}',
  percent: '{percent}',
  resetAt: '{resetAt}',
  message: '{message}',
}

interface QuotaAlertState {
  enabled: boolean
  url: string
  threshold: 'warning' | 'exceeded'
  contentType: 'application/json' | 'text/plain'
  body: string
}

const alertForm = reactive<QuotaAlertState>({
  enabled: false,
  url: '',
  threshold: 'warning',
  contentType: 'application/json',
  body: '',
})
const testingAlert = ref(false)

// 开关打开却没有地址时明确提示，保存会被拦下并回滚。
const alertUrlMissing = computed(() => alertForm.enabled && !alertForm.url.trim())

function applyAlertState(payload: unknown) {
  const p = (payload ?? {}) as Partial<QuotaAlertState>
  alertForm.enabled = Boolean(p.enabled)
  alertForm.url = String(p.url || '')
  alertForm.threshold = p.threshold === 'exceeded' ? 'exceeded' : 'warning'
  alertForm.contentType = p.contentType === 'text/plain' ? 'text/plain' : 'application/json'
  alertForm.body = String(p.body || '')
}

async function loadSettings() {
  try {
    const cfg = await main.Call('setting.getAppConfig')
    appVersion.value = String(cfg?.version || '')
    feedbackUrl.value = String(cfg?.feedbackUrl || '')
    dataRoot.value = String(cfg?.dataRoot || '')
    dataRootIsDefault.value = cfg?.dataRootIsDefault !== false
    updateChannel.value = (cfg?.updateChannel as UpdateChannel) || 'latest'
    updateStore.skippedVersion = String(cfg?.skippedVersion || '')
    autoStart.value = Boolean(await main.Call('setting.getAutoStartEnabled'))
    closeAction.value = String((await main.Call('setting.getCloseAction')) || '')
    applyAlertState(await main.Call('setting.getQuotaAlert'))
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

function onChannelChange(event: RadioChangeEvent) {
  doUpdateChannel(event.target.value as UpdateChannel)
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

async function doUpdateChannel(channel: UpdateChannel) {
  try {
    await setUpdateChannel(channel)
    updateChannel.value = channel
    updateStore.skippedVersion = ''
    versionMessage.value = ''
    versionMessageVersion.value = ''
  } catch (error) {
    message.error(String(error))
  }
}

async function doCheckVersion() {
  checkingVersion.value = true
  versionMessage.value = ''
  versionMessageVersion.value = ''
  try {
    // 手动检查不受「跳过此版本」限制。
    await checkVersionAndPrompt({ showLatestMessage: true, showErrorMessage: true, manual: true })
    const state = updateStore.state
    if (state?.state === 'up-to-date') {
      versionMessage.value = t('settings.version.latestVersion')
    } else if (state?.state === 'available' || state?.state === 'ready') {
      versionMessage.value = t('settings.version.newVersion', {
        version: state.latestVersion,
      })
      versionMessageVersion.value = state.latestVersion || ''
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

async function saveAlert(): Promise<boolean> {
  // 开关打开但地址为空：不提交，回读后端状态把界面回滚，避免「开着却没地址」。
  if (alertForm.enabled && !alertForm.url.trim()) {
    message.warning(t('settings.alert.urlRequired'))
    applyAlertState(await main.Call('setting.getQuotaAlert'))
    return false
  }
  await main.Call('setting.setQuotaAlert', {
    enabled: alertForm.enabled,
    url: alertForm.url,
    threshold: alertForm.threshold,
    contentType: alertForm.contentType,
    body: alertForm.body,
  })
  return true
}

async function doSaveAlert() {
  try {
    await saveAlert()
  } catch (error) {
    message.error(String(error))
    // 保存失败（如非空但非法的 URL）时回读后端配置，界面不能停留在未生效的新值上。
    try {
      applyAlertState(await main.Call('setting.getQuotaAlert'))
    } catch (reloadError) {
      message.error(String(reloadError))
    }
  }
}

function onAlertEnabledChange(checked: boolean) {
  alertForm.enabled = checked
  doSaveAlert()
}

function onAlertThresholdChange(event: RadioChangeEvent) {
  alertForm.threshold = event.target.value === 'exceeded' ? 'exceeded' : 'warning'
  doSaveAlert()
}

function onAlertContentTypeChange(event: RadioChangeEvent) {
  alertForm.contentType = event.target.value === 'text/plain' ? 'text/plain' : 'application/json'
  doSaveAlert()
}

async function doTestAlert() {
  if (testingAlert.value) return
  if (!alertForm.url.trim()) {
    message.warning(t('settings.alert.urlRequired'))
    return
  }
  testingAlert.value = true
  try {
    await main.Call('setting.testQuotaAlert', {
      enabled: true,
      url: alertForm.url,
      threshold: alertForm.threshold,
      contentType: alertForm.contentType,
      body: alertForm.body,
    })
    message.success(t('settings.alert.testSuccess'))
  } catch (error) {
    message.error(t('settings.alert.testFailed', { msg: String(error) }))
  } finally {
    testingAlert.value = false
  }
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
  testActionSet('QuotaSetting.setLocale', (params: unknown) => doLocale((params as { locale: LocaleCode }).locale))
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
  testActionSet('QuotaSetting.getUpdateChannel', () => ({
    channel: updateChannel.value,
    skippedVersion: updateStore.skippedVersion,
  }))
  testActionSet('QuotaSetting.setUpdateChannel', (params: unknown) =>
    doUpdateChannel((params as { channel: UpdateChannel }).channel)
  )
  testActionSet('QuotaSetting.openUpdateModal', () => {
    showUpdateModal()
    return true
  })
  testActionSet('QuotaSetting.checkUpdate', async () => checkUpdateOnly())
  testActionSet('QuotaSetting.simulateUpdateState', (params: unknown) => {
    const p = (params ?? {}) as { state?: unknown; skippedVersion?: string }
    if ('state' in p) updateStore.state = (p.state as typeof updateStore.state) ?? null
    if (p.skippedVersion !== undefined) updateStore.skippedVersion = p.skippedVersion
    return { state: updateStore.state, skippedVersion: updateStore.skippedVersion }
  })
  testActionSet('QuotaSetting.simulateVersionMessage', (params: unknown) => {
    const p = (params ?? {}) as { message?: string; version?: string }
    versionMessage.value = String(p.message ?? '')
    versionMessageVersion.value = String(p.version ?? updateStore.state?.latestVersion ?? '')
    return visibleVersionMessage.value
  })
  testActionSet('QuotaSetting.skipVersion', async (params: unknown) => {
    await skipUpdateVersion((params as { version?: string })?.version)
    return updateStore.skippedVersion
  })
  testActionSet('QuotaSetting.openFeedback', () => {
    showFeedback.value = true
    return true
  })
  testActionSet('QuotaSetting.closeFeedback', () => {
    showFeedback.value = false
    return true
  })
  testActionSet('QuotaSetting.getAlert', () => ({ ...alertForm }))
  testActionSet('QuotaSetting.setAlert', async (params: unknown) => {
    const p = (params ?? {}) as Partial<QuotaAlertState>
    alertForm.enabled = Boolean(p.enabled)
    alertForm.url = String(p.url ?? '')
    alertForm.threshold = p.threshold === 'exceeded' ? 'exceeded' : 'warning'
    alertForm.contentType = p.contentType === 'text/plain' ? 'text/plain' : 'application/json'
    alertForm.body = String(p.body ?? '')
    // 走真实保存流程：失败时与界面一样回读后端配置回滚。
    await doSaveAlert()
    return { ...alertForm }
  })
  testActionSet('QuotaSetting.testAlert', async (params: unknown) => {
    const p = (params ?? {}) as Partial<QuotaAlertState>
    try {
      await main.Call('setting.testQuotaAlert', {
        enabled: true,
        url: p.url ?? alertForm.url,
        threshold: p.threshold ?? alertForm.threshold,
        contentType: p.contentType ?? alertForm.contentType,
        body: p.body ?? alertForm.body,
      })
      return { ok: true }
    } catch (error) {
      return { ok: false, error: String((error as Error)?.message ?? error) }
    }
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
    'QuotaSetting.getUpdateChannel',
    'QuotaSetting.setUpdateChannel',
    'QuotaSetting.openUpdateModal',
    'QuotaSetting.checkUpdate',
    'QuotaSetting.simulateUpdateState',
    'QuotaSetting.simulateVersionMessage',
    'QuotaSetting.skipVersion',
    'QuotaSetting.openFeedback',
    'QuotaSetting.closeFeedback',
    'QuotaSetting.getAlert',
    'QuotaSetting.setAlert',
    'QuotaSetting.testAlert',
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
.setting-row-wrap {
  flex-wrap: wrap;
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
.alert-url,
.alert-body {
  margin-top: 6px;
}
.alert-warning {
  font-size: 11px;
  color: var(--token-danger);
  margin-top: 2px;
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
