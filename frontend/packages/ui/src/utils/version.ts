import { Button, Modal, message } from 'ant-design-vue'
import { h, reactive } from 'vue'
import { BrowserOpenURL, EventsOn } from '../../wailsjs/runtime/runtime'
import { main, type UpdateInstallResult, type UpdateState } from '../api/call'
import { useAppStore } from '../stores/app'

/** 更新通道：off 只关闭自动检查，手动检查仍然可用。 */
export type UpdateChannel = 'off' | 'stable' | 'beta' | 'latest'

const UPDATE_CHANNELS: UpdateChannel[] = ['off', 'stable', 'beta', 'latest']

/**
 * 是否为 App Store 构建（VITE_APPSTORE_BUILD=true）。
 * App Store 版本禁止应用内自更新，因此不展示检测入口，也不自动检测。
 */
export const isAppStoreBuild = import.meta.env.VITE_APPSTORE_BUILD === 'true'

/** 手动下载页（后端未返回 release.url 时使用）。 */
const DOWNLOAD_PAGE = 'https://open.tecmz.com/quotapanel'

/** 后端推送的升级状态（update:state 事件或 update.getState 拉取）。 */
export const updateStore = reactive<{ state: UpdateState | null; skippedVersion: string }>({
  state: null,
  skippedVersion: '',
})

/** 下载弹窗与「最小化」悬浮球共享的界面状态。 */
export const updateUI = reactive<{ modalVisible: boolean; minimized: boolean }>({
  modalVisible: false,
  minimized: false,
})

export function showUpdateModal(): void {
  updateUI.modalVisible = true
  updateUI.minimized = false
}

export function hideUpdateToBackground(): void {
  updateUI.modalVisible = false
  updateUI.minimized = true
}

export function reopenUpdateModal(): void {
  updateUI.modalVisible = true
  updateUI.minimized = false
}

let bindOnce = false

/** 只订阅一次后端进度事件，并拉取初始状态。 */
export function bindUpdateEvents(): void {
  if (bindOnce) return
  bindOnce = true
  EventsOn('update:state', (state: UpdateState) => {
    updateStore.state = state
    const appStore = useAppStore()
    if (state.state === 'ready') {
      if (!updateUI.minimized) {
        updateUI.modalVisible = true
      }
      message.success(appStore.t('settings.version.updateReady'))
    } else if (state.state === 'failed') {
      updateUI.modalVisible = true
      message.error(state.error || appStore.t('settings.version.updateFailed'))
    }
  })
  main
    .Call('update.getState')
    .then((state) => {
      updateStore.state = state
    })
    .catch(() => {
      // 浏览器调试模式没有后端绑定，忽略即可
    })
}

/** 拆出版本号里的数字段（忽略 v 前缀与 -beta 之类的后缀）。 */
function versionParts(version: string): number[] {
  return version
    .trim()
    .replace(/^v/i, '')
    .split(/[.+-]/)
    .map((part) => Number.parseInt(part, 10))
    .filter((part) => Number.isFinite(part))
}

/** current 是否已达到（或超过）target，用于隐藏「已跳过版本」等过期提示。 */
export function isVersionAtLeast(current: string, target: string): boolean {
  const a = versionParts(current)
  const b = versionParts(target)
  if (!a.length || !b.length) return false
  const length = Math.max(a.length, b.length)
  for (let i = 0; i < length; i += 1) {
    const left = a[i] ?? 0
    const right = b[i] ?? 0
    if (left > right) return true
    if (left < right) return false
  }
  return true
}

let cachedAppVersion: string | null = null

/** 从后端读取应用版本号（带缓存）。 */
export async function getAppVersion(): Promise<string> {
  if (cachedAppVersion) return cachedAppVersion
  const cfg = await main.Call('setting.getAppConfig')
  cachedAppVersion = (cfg.version as string) || ''
  return cachedAppVersion
}

export interface VersionCheckOptions {
  /** 已是最新版本时提示 */
  showLatestMessage?: boolean
  /** 检测失败时提示 */
  showErrorMessage?: boolean
  /** 手动检查：不受「跳过此版本」限制 */
  manual?: boolean
  /** 自动检查时传入配置里已跳过的版本 */
  skippedVersion?: string
}

/**
 * 更新确认弹窗：在「稍后」和「下载更新」之外提供「跳过此版本」，
 * 自动检查跳过某个版本后，下次出现同一版本不再打扰。
 */
function promptUpdate(args: { content: string; confirmText: string; onConfirm: () => void; onSkip: () => void }): void {
  const appStore = useAppStore()
  let modal: { destroy: () => void } | null = null
  const closeThen = (fn: () => void) => () => {
    modal?.destroy()
    fn()
  }
  modal = Modal.confirm({
    title: appStore.t('settings.version.updateAvailable'),
    content: args.content,
    footer: () =>
      h('div', { style: 'display:flex;justify-content:flex-end;gap:8px' }, [
        h(Button, { onClick: closeThen(args.onSkip) }, () => appStore.t('settings.version.skipThisVersion')),
        h(Button, { onClick: closeThen(() => {}) }, () => appStore.t('settings.version.later')),
        h(Button, { type: 'primary', onClick: closeThen(args.onConfirm) }, () => args.confirmText),
      ]),
  })
}

/** 记录跳过的版本：自动检查不再提示该版本，手动检查不受影响。 */
export async function skipUpdateVersion(version?: string): Promise<void> {
  bindUpdateEvents()
  const appStore = useAppStore()
  const target = version || updateStore.state?.latestVersion || ''
  if (!target) return
  await main.Call('update.skipVersion', { version: target })
  updateStore.skippedVersion = target
  // 同一版本若已作为 available 提示过，立即撤下，避免设置页继续显示更新横幅。
  if (updateStore.state?.state === 'available' && updateStore.state.latestVersion === target) {
    updateStore.state = null
  }
  message.success(appStore.t('settings.version.skipDone', { version: target }))
}

/**
 * 检测新版本并按结果给出下一步：
 * - 存在可自动安装的资产：询问后开始后台下载（进度通过 update:state 推送）
 * - 只有手动安装包（dmg / deb）或后端给的是下载页：询问后打开浏览器
 * - 已是最新版本：按需提示
 */
export async function checkVersionAndPrompt(options: VersionCheckOptions = {}): Promise<boolean> {
  const { showLatestMessage = false, showErrorMessage = false, manual = false, skippedVersion = '' } = options
  const appStore = useAppStore()
  bindUpdateEvents()

  // 已经下载完成时直接回到安装弹窗，避免重复下载。
  if (updateStore.state?.state === 'ready') {
    showUpdateModal()
    return true
  }

  try {
    // 不指定 channel：后端使用配置里保存的通道（off 时手动检查走 latest）。
    const state = await main.Call('update.check', {})
    const release = state.release

    // 自动检查命中已跳过的版本时静默忽略，也不把 available 写进全局状态，
    // 否则设置页会按 available 显示「发现新版本」横幅。
    if (!manual && skippedVersion && release?.version === skippedVersion) return false

    updateStore.state = state

    if (state.state === 'up-to-date') {
      if (showLatestMessage) {
        message.success(appStore.t('settings.version.latestVersion'))
      }
      return false
    }
    if (state.state === 'failed') {
      throw new Error(state.error || 'check failed')
    }
    if (!release) return false

    const onSkip = () => {
      skipUpdateVersion(release.version).catch((error) => {
        message.error(String(error))
      })
    }

    if (!state.asset) {
      promptUpdate({
        content: appStore.t('settings.version.updateConfirm', { version: release.version }),
        confirmText: appStore.t('common.yes'),
        onConfirm: () => BrowserOpenURL(release.url || DOWNLOAD_PAGE),
        onSkip,
      })
      return true
    }

    promptUpdate({
      content: appStore.t('settings.version.downloadConfirm', {
        version: release.version,
        summary: release.summary || '',
      }),
      confirmText: appStore.t('settings.version.downloadUpdate'),
      onConfirm: () => {
        downloadUpdate().catch((err) => {
          message.error(String(err))
        })
      },
      onSkip,
    })
    return true
  } catch (e) {
    console.error('Version check failed:', e)
    if (showErrorMessage) {
      message.error(appStore.t('settings.version.checkFailed'))
    }
    return false
  }
}

/** 只执行检测，不弹确认框（自动化测试使用）。不传通道时使用配置里保存的通道。 */
export async function checkUpdateOnly(channel?: UpdateChannel): Promise<UpdateState> {
  bindUpdateEvents()
  const args: { channel?: string } = UPDATE_CHANNELS.includes(channel as UpdateChannel) ? { channel } : {}
  const state = await main.Call('update.check', args)
  updateStore.state = state
  return state
}

/** 开始后台下载并打开进度弹窗。 */
export async function downloadUpdate(): Promise<void> {
  bindUpdateEvents()
  showUpdateModal()
  await main.Call('update.download')
}

/** 安装已下载版本；成功后应用会退出（macOS / Windows 由安装助手自动重启）。 */
export async function installUpdate(): Promise<UpdateInstallResult> {
  bindUpdateEvents()
  return main.Call('update.install')
}

/** 切换 off / latest / stable / beta 更新通道（持久化并清空跳过版本）。 */
export async function setUpdateChannel(channel: UpdateChannel): Promise<UpdateState> {
  bindUpdateEvents()
  const state = await main.Call('update.setChannel', { channel })
  updateStore.state = state
  return state
}

/** 启动后延迟自动检测（不打扰用户：不提示最新 / 失败）。 */
export function autoCheckVersion(delayMs: number = 5000): void {
  bindUpdateEvents()
  setTimeout(async () => {
    let cfg: Record<string, unknown> | null = null
    try {
      cfg = await main.Call('setting.getAppConfig')
    } catch {
      // 拿不到配置时按默认行为继续检测
    }
    if (cfg?.updateCheckDisabled) return
    if (cfg?.updateChannel === 'off') return
    checkVersionAndPrompt({
      showLatestMessage: false,
      showErrorMessage: false,
      skippedVersion: String(cfg?.skippedVersion || ''),
    })
  }, delayMs)
}
