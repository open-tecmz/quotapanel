<script setup lang="ts">
import { message } from 'ant-design-vue'
import type { FormInstance } from 'ant-design-vue'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { QuotaAccount, QuotaProviderInfo } from '../../api/main'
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

function resetCustomState() {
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
    } else {
      formState.provider = props.providers[0]?.id ?? ''
      formState.name = ''
      formState.key = ''
      formState.note = ''
      resetCustomState()
    }
    formRef.value?.clearValidate()
  }
)

const currentProvider = computed(() => props.providers.find((p) => p.id === formState.provider))

// Custom API всегда в конце списка провайдеров.
const sortedProviders = computed(() => {
  const list = [...props.providers]
  const idx = list.findIndex((p) => p.id === 'custom')
  if (idx >= 0) list.push(list.splice(idx, 1)[0])
  return list
})

// Custom API — ключ генерируется из полей формы, вводить его вручную не нужно.
const isCustomProvider = computed(() => currentProvider.value?.id === 'custom')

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

async function testSubmit() {
  await handleSubmit()
}

function testSearch(keyword: string): string[] {
  return sortedProviders.value.filter((provider) => matchesProvider(provider, keyword)).map((provider) => provider.id)
}

defineExpose({ testFill, testSubmit, testSearch })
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
          <a-input-password v-model:value="customState.token" :placeholder="t('quota.account.customForm.tokenPlaceholder')" />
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
</style>
