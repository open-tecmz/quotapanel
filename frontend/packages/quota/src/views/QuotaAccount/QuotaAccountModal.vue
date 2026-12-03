<script setup lang="ts">
import { message } from 'ant-design-vue'
import type { FormInstance } from 'ant-design-vue'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FlaskConical } from 'lucide-vue-next'
import type { QuotaAccount, QuotaProviderInfo, QuotaSnapshot } from '../../api/main'
import { main } from '../../api/main'

const { t } = useI18n()

const props = defineProps<{
  open: boolean
  providers: QuotaProviderInfo[]
  account?: QuotaAccount | null
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  saved: [account: QuotaAccount]
}>()

const formRef = ref<FormInstance>()
const submitting = ref(false)

const formState = reactive({
  provider: '',
  name: '',
  key: '',
  note: '',
})

// ── Custom API провайдер: форма собирает JSON-конфиг в поле Key ──────────────
interface CustomBalanceRow {
  label: string
  path: string
  subtractPath: string
  format: string
}
interface CustomStatRow {
  label: string
  path: string
  format: string
}
interface CustomWindowRow {
  label: string
  usedPath: string
  limitPath: string
  resetPath: string
}

const customState = reactive({
  url: '',
  method: 'GET',
  auth: 'bearer',
  token: '',
  queryKey: 'key',
  headersText: '',
  currency: '$',
  unitDivisor: 1,
  plan: '',
  balances: [] as CustomBalanceRow[],
  stats: [] as CustomStatRow[],
  windows: [] as CustomWindowRow[],
})

// ── Custom API 预设 ────────────────────────────────────────────────────────
// 仓库里没有真实的 New API / One API 响应样例，预设只填通用字段（鉴权方式、单位除数）
// 与可编辑的示例地址；端点路径和 JSON 路径由用户按实际返回填写。
type CustomPresetId = 'newapi' | 'oneapi' | 'blank'

const customPreset = ref<CustomPresetId>('blank')

const customPresets: Array<{ id: CustomPresetId; labelKey: string }> = [
  { id: 'newapi', labelKey: 'quota.account.customForm.presetNewApi' },
  { id: 'oneapi', labelKey: 'quota.account.customForm.presetOneApi' },
  { id: 'blank', labelKey: 'quota.account.customForm.presetBlank' },
]

function applyCustomPreset(id: CustomPresetId) {
  customPreset.value = id
  resetCustomState()
  if (id === 'blank') return
  customState.url = id === 'newapi' ? 'https://your-newapi-host' : 'https://your-oneapi-host'
  customState.method = 'GET'
  customState.auth = 'bearer'
  customState.unitDivisor = 500000
  customState.balances = [{ label: '', path: '', subtractPath: '', format: 'money' }]
}

function onCustomPresetChange(value: unknown) {
  applyCustomPreset(String(value) as CustomPresetId)
}

// ── Custom API 测试配置 ────────────────────────────────────────────────────
const customTesting = ref(false)
const customTestError = ref('')
const customTestPreview = ref<QuotaSnapshot | null>(null)

interface CustomTestResult {
  ok: boolean
  preview?: QuotaSnapshot
  error?: string
}

function resetCustomState() {
  customTestError.value = ''
  customTestPreview.value = null
  customState.url = ''
  customState.method = 'GET'
  customState.auth = 'bearer'
  customState.token = ''
  customState.queryKey = 'key'
  customState.headersText = ''
  customState.currency = '$'
  customState.unitDivisor = 1
  customState.plan = ''
  customState.balances = []
  customState.stats = []
  customState.windows = []
}

// Заполняет форму из JSON-конфигурации; неизвестные поля молча пропускаются.
function loadCustomState(raw: string): boolean {
  try {
    const cfg = JSON.parse(raw)
    if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) return false
    resetCustomState()
    customState.url = String(cfg.url ?? '')
    customState.method = String(cfg.method ?? 'GET').toUpperCase() === 'POST' ? 'POST' : 'GET'
    customState.auth = String(cfg.auth ?? 'bearer')
    customState.token = String(cfg.token ?? '')
    customState.queryKey = String(cfg.query_key ?? 'key')
    const headers = (cfg.headers ?? {}) as Record<string, unknown>
    customState.headersText = Object.entries(headers)
      .map(([k, v]) => `${k}: ${String(v)}`)
      .join('\n')
    customState.currency = String(cfg.currency ?? '$')
    const divisor = Number(cfg.unit_divisor)
    customState.unitDivisor = Number.isFinite(divisor) && divisor > 0 ? divisor : 1
    customState.plan = String(cfg.plan ?? '')
    customState.balances = ((cfg.balances ?? []) as Record<string, unknown>[]).map((row) => ({
      label: String(row.label ?? ''),
      path: String(row.path ?? ''),
      subtractPath: String(row.subtract_path ?? ''),
      format: String(row.format ?? 'money'),
    }))
    customState.stats = ((cfg.stats ?? []) as Record<string, unknown>[]).map((row) => ({
      label: String(row.label ?? ''),
      path: String(row.path ?? ''),
      format: String(row.format ?? 'raw'),
    }))
    customState.windows = ((cfg.windows ?? []) as Record<string, unknown>[]).map((row) => ({
      label: String(row.label ?? ''),
      usedPath: String(row.used_path ?? ''),
      limitPath: String(row.limit_path ?? ''),
      resetPath: String(row.reset_path ?? ''),
    }))
    return true
  } catch {
    return false
  }
}

// Собирает JSON-конфигурацию из формы; пустые опциональные поля не попадают в конфиг.
function buildCustomConfig(): string {
  const cfg: Record<string, unknown> = {
    url: customState.url.trim(),
    method: customState.method,
    auth: customState.auth,
  }
  if (customState.auth !== 'none') cfg.token = customState.token.trim()
  if (customState.auth === 'query') cfg.query_key = customState.queryKey.trim() || 'key'
  const headers: Record<string, string> = {}
  for (const line of customState.headersText.split('\n')) {
    const text = line.trim()
    if (!text) continue
    const idx = text.indexOf(':')
    if (idx <= 0) continue
    const name = text.slice(0, idx).trim()
    const value = text.slice(idx + 1).trim()
    if (name) headers[name] = value
  }
  if (Object.keys(headers).length > 0) cfg.headers = headers
  cfg.currency = customState.currency.trim() || '$'
  const divisor = Number(customState.unitDivisor)
  cfg.unit_divisor = Number.isFinite(divisor) && divisor > 0 ? divisor : 1
  if (customState.plan.trim()) cfg.plan = customState.plan.trim()
  if (customState.balances.length > 0) {
    cfg.balances = customState.balances.map((row) => {
      const out: Record<string, unknown> = { label: row.label.trim(), path: row.path.trim(), format: row.format }
      if (row.subtractPath.trim()) out.subtract_path = row.subtractPath.trim()
      return out
    })
  }
  if (customState.stats.length > 0) {
    cfg.stats = customState.stats.map((row) => ({
      label: row.label.trim(),
      path: row.path.trim(),
      format: row.format,
    }))
  }
  if (customState.windows.length > 0) {
    cfg.windows = customState.windows.map((row) => {
      const out: Record<string, unknown> = {
        label: row.label.trim(),
        used_path: row.usedPath.trim(),
        limit_path: row.limitPath.trim(),
      }
      if (row.resetPath.trim()) out.reset_path = row.resetPath.trim()
      return out
    })
  }
  return JSON.stringify(cfg)
}

const isEdit = computed(() => !!props.account)

const rules = computed(() => ({
  provider: [{ required: true, message: t('quota.account.chooseProvider'), trigger: 'change' }],
  key:
    isEdit.value ||
    currentProvider.value?.mode === 'browser' ||
    currentProvider.value?.keyOptional ||
    currentProvider.value?.id === 'custom'
      ? []
      : [{ required: true, message: t('quota.account.enterKey'), trigger: 'blur' }],
}))

watch(
  () => props.open,
  (val) => {
    if (!val) return
    if (props.account) {
      formState.provider = props.account.provider
      formState.name = props.account.name
      formState.key = ''
      formState.note = props.account.note
      if (props.account.provider === 'custom') loadCustomState(props.account.key)
      else resetCustomState()
      customPreset.value = 'blank'
    } else {
      formState.provider = props.providers[0]?.id ?? ''
      formState.name = ''
      formState.key = ''
      formState.note = ''
      resetCustomState()
      customPreset.value = 'blank'
    }
    formRef.value?.clearValidate()
  }
)

const currentProvider = computed(() => props.providers.find((p) => p.id === formState.provider))

// 切换供应商时清空上一次「测试配置」的结果，避免旧预览 / 旧报错串到新表单。
watch(
  () => formState.provider,
  () => {
    customTestError.value = ''
    customTestPreview.value = null
  }
)

// Custom API всегда в конце списка провайдеров.
const sortedProviders = computed(() => {
  const list = [...props.providers]
  const idx = list.findIndex((p) => p.id === 'custom')
  if (idx >= 0) list.push(list.splice(idx, 1)[0])
  return list
})

// Custom API — ключ генерируется из полей формы, вводить его вручную не нужно.
const isCustomProvider = computed(() => currentProvider.value?.id === 'custom')

const hasCustomPreviewData = computed(() => {
  const snap = customTestPreview.value
  if (!snap) return false
  return Boolean(snap.plan) || snap.balances.length > 0 || snap.stats.length > 0 || snap.windows.length > 0
})

// 测试配置：用表单当前内容向真实地址发一次请求，返回解析后的预览，不写数据库。
async function doTestCustom(): Promise<CustomTestResult> {
  if (customTesting.value) return { ok: false, error: '' }
  customTestError.value = ''
  customTestPreview.value = null
  if (!customState.url.trim()) {
    customTestError.value = t('quota.account.customForm.needUrl')
    return { ok: false, error: customTestError.value }
  }
  if (customState.auth !== 'none' && !customState.token.trim()) {
    customTestError.value = t('quota.account.customForm.needToken')
    return { ok: false, error: customTestError.value }
  }
  let raw: string
  try {
    raw = buildCustomConfig()
  } catch (e: unknown) {
    customTestError.value = t('quota.account.customForm.configError', {
      msg: e instanceof Error ? e.message : String(e),
    })
    return { ok: false, error: customTestError.value }
  }
  customTesting.value = true
  try {
    const snap = await main.Call('quota.testCustom', { key: raw })
    customTestPreview.value = snap
    message.success(t('quota.account.customForm.testSuccess'))
    return { ok: true, preview: snap }
  } catch (e: unknown) {
    customTestError.value = e instanceof Error ? e.message : String(e)
    return { ok: false, error: customTestError.value }
  } finally {
    customTesting.value = false
  }
}

function addCustomBalance() {
  customState.balances.push({ label: '', path: '', subtractPath: '', format: 'money' })
}
function addCustomStat() {
  customState.stats.push({ label: '', path: '', format: 'raw' })
}
function addCustomWindow() {
  customState.windows.push({ label: '', usedPath: '', limitPath: '', resetPath: '' })
}

// Match a provider against the search keyword (name / id / description).
function matchesProvider(provider: QuotaProviderInfo, keyword: string): boolean {
  const query = keyword.trim().toLowerCase()
  if (!query) return true
  return [provider.name, provider.id, provider.description].some((field) =>
    String(field || '')
      .toLowerCase()
      .includes(query)
  )
}

// Custom filter for the searchable provider select.
function filterProvider(input: string, option: unknown): boolean {
  const value = (option as { value?: string } | undefined)?.value
  const provider = props.providers.find((item) => item.id === value)
  if (!provider) return true
  return matchesProvider(provider, input)
}

function handleCancel() {
  emit('update:open', false)
}

async function handleSubmit() {
  try {
    await formRef.value?.validateFields()
  } catch {
    return
  }
  let keyToSend = formState.key
  if (currentProvider.value?.id === 'custom') {
    // Собираем конфигурацию из формы; при редактировании восстанавливаем из полей,
    // а не из «пустой ключ = оставить старый» — поля уже заполнены прежними значениями.
    if (!customState.url.trim()) {
      message.error(t('quota.account.customForm.needUrl'))
      return
    }
    if (customState.auth !== 'none' && !customState.token.trim()) {
      message.error(t('quota.account.customForm.needToken'))
      return
    }
    try {
      keyToSend = buildCustomConfig()
    } catch (e: unknown) {
      message.error(t('quota.account.customForm.configError', { msg: e instanceof Error ? e.message : String(e) }))
      return
    }
  }
  submitting.value = true
  try {
    let saved: QuotaAccount
    if (props.account) {
      saved = await main.Call('quota.updateAccount', {
        id: props.account.id,
        name: formState.name,
        key: keyToSend,
        note: formState.note,
      })
      message.success(t('quota.account.saved'))
    } else {
      saved = await main.Call('quota.addAccount', {
        provider: formState.provider,
        name: formState.name,
        key: keyToSend,
        note: formState.note,
      })
      message.success(t('quota.account.added'))
    }
    emit('update:open', false)
    emit('saved', saved)
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

function testFill(data: { provider?: string; name?: string; key?: string; note?: string }) {
  if (data.provider !== undefined) formState.provider = data.provider
  if (data.name !== undefined) formState.name = data.name
  if (data.key !== undefined) formState.key = data.key
  if (data.note !== undefined) formState.note = data.note
}

interface CustomFillPayload {
  provider?: string
  url?: string
  method?: string
  auth?: string
  token?: string
  queryKey?: string
  headersText?: string
  currency?: string
  unitDivisor?: number
  plan?: string
  balances?: CustomBalanceRow[]
  stats?: CustomStatRow[]
  windows?: CustomWindowRow[]
}

function testFillCustom(data: CustomFillPayload) {
  formState.provider = data.provider ?? 'custom'
  if (data.url !== undefined) customState.url = data.url
  if (data.method !== undefined) customState.method = data.method
  if (data.auth !== undefined) customState.auth = data.auth
  if (data.token !== undefined) customState.token = data.token
  if (data.queryKey !== undefined) customState.queryKey = data.queryKey
  if (data.headersText !== undefined) customState.headersText = data.headersText
  if (data.currency !== undefined) customState.currency = data.currency
  if (data.unitDivisor !== undefined) customState.unitDivisor = data.unitDivisor
  if (data.plan !== undefined) customState.plan = data.plan
  if (data.balances !== undefined) customState.balances = data.balances
  if (data.stats !== undefined) customState.stats = data.stats
  if (data.windows !== undefined) customState.windows = data.windows
  return true
}

async function testSubmit() {
  await handleSubmit()
}

async function testTestCustom(): Promise<CustomTestResult> {
  return await doTestCustom()
}

function testApplyPreset(id: string) {
  applyCustomPreset(id as CustomPresetId)
  return true
}

function testCustomState() {
  return {
    preset: customPreset.value,
    url: customState.url,
    auth: customState.auth,
    unitDivisor: customState.unitDivisor,
    balances: customState.balances.length,
  }
}

function testSearch(keyword: string): string[] {
  return sortedProviders.value.filter((provider) => matchesProvider(provider, keyword)).map((provider) => provider.id)
}

defineExpose({
  testFill,
  testFillCustom,
  testApplyPreset,
  testCustomState,
  testSubmit,
  testTestCustom,
  testSearch,
})
</script>

<template>
  <a-modal
    :open="open"
    :title="isEdit ? t('quota.account.editTitle') : t('quota.account.addTitle')"
    width="min(600px, 90vw)"
    :confirm-loading="submitting"
    :ok-text="isEdit ? t('quota.account.save') : t('quota.account.add')"
    :cancel-text="t('quota.account.cancel')"
    @ok="handleSubmit"
    @cancel="handleCancel"
  >
    <a-form ref="formRef" :model="formState" :rules="rules" layout="vertical" class="mt-4">
      <a-form-item :label="t('quota.account.provider')" name="provider">
        <a-select
          v-model:value="formState.provider"
          show-search
          :disabled="isEdit"
          :filter-option="filterProvider"
          :placeholder="t('quota.account.chooseProvider')"
        >
          <a-select-option v-for="p in sortedProviders" :key="p.id" :value="p.id">
            {{ p.name }}（{{ p.mode === 'api' ? t('quota.account.apiMode') : t('quota.account.browserMode') }}）
          </a-select-option>
        </a-select>
        <div v-if="currentProvider" class="field-hint">
          {{ currentProvider.description }}
        </div>
      </a-form-item>

      <a-form-item :label="t('quota.account.name')" name="name">
        <a-input
          v-model:value="formState.name"
          :maxlength="50"
          :placeholder="currentProvider?.name || t('quota.account.customName')"
        />
      </a-form-item>

      <template v-if="isCustomProvider">
        <a-form-item :label="t('quota.account.customForm.preset')">
          <a-select :value="customPreset" @change="onCustomPresetChange">
            <a-select-option v-for="preset in customPresets" :key="preset.id" :value="preset.id">
              {{ t(preset.labelKey) }}
            </a-select-option>
          </a-select>
          <div class="field-hint">{{ t('quota.account.customForm.presetHint') }}</div>
        </a-form-item>
        <a-form-item :label="t('quota.account.customForm.url')" required>
          <a-input v-model:value="customState.url" placeholder="https://api.example.com/v1/credits" />
        </a-form-item>
        <div class="custom-grid">
          <a-form-item :label="t('quota.account.customForm.method')">
            <a-select v-model:value="customState.method">
              <a-select-option value="GET">GET</a-select-option>
              <a-select-option value="POST">POST</a-select-option>
            </a-select>
          </a-form-item>
          <a-form-item :label="t('quota.account.customForm.auth')">
            <a-select v-model:value="customState.auth">
              <a-select-option value="bearer">{{ t('quota.account.customForm.authBearer') }}</a-select-option>
              <a-select-option value="token">{{ t('quota.account.customForm.authToken') }}</a-select-option>
              <a-select-option value="query">{{ t('quota.account.customForm.authQuery') }}</a-select-option>
              <a-select-option value="none">{{ t('quota.account.customForm.authNone') }}</a-select-option>
            </a-select>
          </a-form-item>
        </div>
        <a-form-item v-if="customState.auth !== 'none'" :label="t('quota.account.customForm.token')" required>
          <a-input-password
            v-model:value="customState.token"
            :placeholder="t('quota.account.customForm.tokenPlaceholder')"
          />
        </a-form-item>
        <a-form-item v-if="customState.auth === 'query'" :label="t('quota.account.customForm.queryKey')">
          <a-input v-model:value="customState.queryKey" placeholder="key" />
        </a-form-item>
        <a-form-item :label="t('quota.account.customForm.headers')">
          <a-textarea
            v-model:value="customState.headersText"
            :rows="2"
            :placeholder="t('quota.account.customForm.headersHint')"
          />
        </a-form-item>
        <div class="custom-grid custom-grid-3">
          <a-form-item :label="t('quota.account.customForm.currency')">
            <a-input v-model:value="customState.currency" placeholder="$" />
          </a-form-item>
          <a-form-item :label="t('quota.account.customForm.unitDivisor')">
            <a-input-number v-model:value="customState.unitDivisor" :min="1" style="width: 100%" />
          </a-form-item>
          <a-form-item :label="t('quota.account.customForm.plan')">
            <a-input v-model:value="customState.plan" :placeholder="t('quota.account.customForm.plan')" />
          </a-form-item>
        </div>

        <div class="custom-section">
          <div class="custom-section-head">
            <span>{{ t('quota.account.customForm.balances') }}</span>
            <a @click="addCustomBalance">{{ t('quota.account.customForm.add') }}</a>
          </div>
          <div v-for="(row, i) in customState.balances" :key="`b${i}`" class="custom-row">
            <a-input v-model:value="row.label" :placeholder="t('quota.account.customForm.label')" />
            <a-input v-model:value="row.path" :placeholder="t('quota.account.customForm.path')" />
            <a-input v-model:value="row.subtractPath" :placeholder="t('quota.account.customForm.subtractPath')" />
            <a-select v-model:value="row.format" style="width: 96px">
              <a-select-option value="money">{{ t('quota.account.customForm.formatMoney') }}</a-select-option>
              <a-select-option value="int">{{ t('quota.account.customForm.formatInt') }}</a-select-option>
              <a-select-option value="raw">{{ t('quota.account.customForm.formatRaw') }}</a-select-option>
            </a-select>
            <a class="custom-remove" @click="customState.balances.splice(i, 1)">✕</a>
          </div>
        </div>

        <div class="custom-section">
          <div class="custom-section-head">
            <span>{{ t('quota.account.customForm.stats') }}</span>
            <a @click="addCustomStat">{{ t('quota.account.customForm.add') }}</a>
          </div>
          <div v-for="(row, i) in customState.stats" :key="`s${i}`" class="custom-row custom-row-stats">
            <a-input v-model:value="row.label" :placeholder="t('quota.account.customForm.label')" />
            <a-input v-model:value="row.path" :placeholder="t('quota.account.customForm.path')" />
            <a-select v-model:value="row.format" style="width: 96px">
              <a-select-option value="raw">{{ t('quota.account.customForm.formatRaw') }}</a-select-option>
              <a-select-option value="int">{{ t('quota.account.customForm.formatInt') }}</a-select-option>
              <a-select-option value="money">{{ t('quota.account.customForm.formatMoney') }}</a-select-option>
            </a-select>
            <a class="custom-remove" @click="customState.stats.splice(i, 1)">✕</a>
          </div>
        </div>

        <div class="custom-section">
          <div class="custom-section-head">
            <span>{{ t('quota.account.customForm.windows') }}</span>
            <a @click="addCustomWindow">{{ t('quota.account.customForm.add') }}</a>
          </div>
          <div v-for="(row, i) in customState.windows" :key="`w${i}`" class="custom-row custom-row-window">
            <a-input v-model:value="row.label" :placeholder="t('quota.account.customForm.label')" />
            <a-input v-model:value="row.usedPath" :placeholder="t('quota.account.customForm.usedPath')" />
            <a-input v-model:value="row.limitPath" :placeholder="t('quota.account.customForm.limitPath')" />
            <a-input v-model:value="row.resetPath" :placeholder="t('quota.account.customForm.resetPath')" />
            <a class="custom-remove" @click="customState.windows.splice(i, 1)">✕</a>
          </div>
        </div>

        <div class="custom-test">
          <a-button :disabled="customTesting" @click="doTestCustom">
            <div class="inline-flex items-center gap-1">
              <FlaskConical class="w-4 h-4" :class="{ 'animate-spin': customTesting }" aria-hidden="true" />
              {{ customTesting ? t('quota.account.customForm.testing') : t('quota.account.customForm.test') }}
            </div>
          </a-button>
          <span class="custom-test-hint">{{ t('quota.account.customForm.testHint') }}</span>
        </div>

        <a-alert v-if="customTestError" type="error" :message="customTestError" show-icon class="custom-test-alert" />

        <div v-else-if="customTestPreview" class="custom-preview">
          <div class="custom-preview-title">{{ t('quota.account.customForm.previewTitle') }}</div>
          <div v-if="customTestPreview.plan" class="custom-preview-row">
            <span>{{ t('quota.account.customForm.previewPlan') }}</span>
            <span class="custom-preview-value">{{ customTestPreview.plan }}</span>
          </div>
          <div v-for="(item, i) in customTestPreview.balances" :key="`pb${i}`" class="custom-preview-row">
            <span>{{ item.label }}</span>
            <span class="custom-preview-value">{{ item.value }}</span>
          </div>
          <div v-for="(item, i) in customTestPreview.stats" :key="`ps${i}`" class="custom-preview-row">
            <span>{{ item.label }}</span>
            <span class="custom-preview-value">{{ item.value }}</span>
          </div>
          <div v-for="(item, i) in customTestPreview.windows" :key="`pw${i}`" class="custom-preview-row">
            <span>{{ item.label }}</span>
            <span class="custom-preview-value">{{ item.detail || `${Math.round(item.percent)}%` }}</span>
          </div>
          <div v-if="!hasCustomPreviewData" class="custom-preview-empty">
            {{ t('quota.account.customForm.previewEmpty') }}
          </div>
        </div>
      </template>

      <a-form-item
        v-else-if="currentProvider?.mode !== 'browser'"
        :label="currentProvider?.keyLabel || 'Key'"
        name="key"
      >
        <a-input-password
          v-model:value="formState.key"
          :placeholder="
            isEdit
              ? t('quota.account.keepKey')
              : currentProvider?.keyOptional
                ? t('quota.account.keyOptionalHint')
                : currentProvider?.keyHint || t('quota.account.enterKey')
          "
        />
      </a-form-item>

      <a-form-item :label="t('quota.account.note')" name="note">
        <a-textarea
          v-model:value="formState.note"
          :rows="2"
          :maxlength="200"
          :placeholder="t('quota.account.noteHint')"
        />
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<style scoped>
.field-hint {
  font-size: 11px;
  color: #9ca3af;
  margin-top: 4px;
  line-height: 1.5;
}
:global(.dark .field-hint) {
  color: #9ca3af;
}
.custom-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 12px;
}
.custom-grid-3 {
  grid-template-columns: 1fr 1fr 1fr;
}
.custom-section {
  margin-bottom: 12px;
}
.custom-section-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 12px;
  color: #6b7280;
  margin-bottom: 4px;
}
.custom-row {
  display: grid;
  grid-template-columns: 1.2fr 1.4fr 1.2fr 96px auto;
  gap: 6px;
  margin-bottom: 6px;
  align-items: center;
}
.custom-row-stats {
  grid-template-columns: 1.2fr 1.8fr 96px auto;
}
.custom-row-window {
  grid-template-columns: 0.9fr 1.3fr 1.3fr 1.1fr auto;
}
.custom-remove {
  color: #9ca3af;
  padding: 0 4px;
  font-size: 12px;
}
.custom-remove:hover {
  color: #ef4444;
}
.custom-test {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
}
.custom-test-hint {
  font-size: 11px;
  line-height: 1.5;
  color: var(--token-neutral-400);
}
.custom-test-alert {
  margin-bottom: 12px;
}
.custom-preview {
  border: 1px solid var(--token-neutral-200);
  border-radius: 8px;
  padding: 8px 10px;
  margin-bottom: 12px;
  background: var(--token-neutral-50);
}
.custom-preview-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--token-neutral-500);
  margin-bottom: 4px;
}
.custom-preview-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--token-neutral-600);
}
.custom-preview-value {
  font-weight: 500;
  text-align: right;
  overflow-wrap: anywhere;
}
.custom-preview-empty {
  font-size: 12px;
  color: var(--token-neutral-400);
}
:global(.dark .custom-preview) {
  background: var(--token-panel);
  border-color: var(--token-neutral-700);
}
:global(.dark .custom-preview-row) {
  color: var(--token-neutral-300);
}
</style>
