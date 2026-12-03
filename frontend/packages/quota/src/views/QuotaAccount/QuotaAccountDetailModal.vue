<template>
  <a-modal
    :open="open"
    :title="account?.name || t('quota.account.detailTitle')"
    width="min(720px, 90vw)"
    wrap-class-name="quota-detail-modal"
    @cancel="handleCancel"
  >
    <div v-if="account" class="quota-detail">
      <!-- 概览：供应商 · 套餐 / 状态 / 账号 -->
      <div class="detail-head">
        <div class="flex items-center justify-between gap-3 min-w-0">
          <div class="text-[13px] font-semibold text-gray-900 truncate min-w-0">{{ subtitle }}</div>
          <div class="flex items-center gap-1 shrink-0">
            <a-tag v-if="isStale" color="default" class="!mr-0">{{ t('quota.account.statusStale') }}</a-tag>
            <a-tag :color="tagColor" class="!mr-0">{{ tagLabel }}</a-tag>
          </div>
        </div>
        <div
          v-if="snapshot?.accountName && snapshot.accountName !== account.name"
          class="text-[11px] text-gray-500 truncate mt-1"
        >
          {{ snapshot.accountName }}
        </div>
        <div v-if="account.note" class="detail-note text-[11px] text-gray-500 whitespace-pre-line break-words mt-1">
          {{ account.note }}
        </div>
        <div v-if="account.keyMasked" class="font-mono text-[11px] text-gray-400 truncate mt-1">
          {{ account.keyMasked }}
        </div>
      </div>

      <!-- 额度历史：最近 30 天最高额度趋势 -->
      <section class="detail-section">
        <div class="section-title">
          <TrendingUp class="w-3.5 h-3.5 text-primary-500" aria-hidden="true" />
          {{ t('quota.account.history') }}
          <span v-if="historyPeak !== null" class="history-peak">
            {{ t('quota.account.historyPeak', { percent: historyPeak }) }}
          </span>
        </div>
        <div class="history-chart">
          <svg
            v-if="sparkline"
            class="history-svg"
            :viewBox="`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`"
            preserveAspectRatio="none"
            role="img"
            :aria-label="t('quota.account.history')"
          >
            <path :d="sparkline.area" class="history-area" />
            <polyline :points="sparkline.line" class="history-line" />
            <line
              v-for="(dot, index) in sparkline.dots"
              :key="index"
              :x1="dot.x"
              :y1="dot.y"
              :x2="dot.x"
              :y2="dot.y"
              class="history-dot"
            >
              <title>{{ dot.label }}</title>
            </line>
          </svg>
          <div v-else class="history-empty">
            {{ historyLoading ? t('quota.account.loading') : t('quota.account.historyEmpty') }}
          </div>
          <div v-if="historyRange" class="history-axis">
            <span>{{ historyRange.start }}</span>
            <span>{{ historyRange.end }}</span>
          </div>
        </div>
      </section>

      <template v-if="snapshot">
        <!-- 额度窗口：展示该订阅的每一种额度窗口 -->
        <section v-if="snapshot.windows.length" class="detail-section">
          <div class="section-title">
            <Gauge class="w-3.5 h-3.5 text-primary-500" aria-hidden="true" />
            {{ t('quota.account.windows') }}
          </div>
          <div class="detail-windows">
            <div v-for="w in snapshot.windows" :key="w.key" class="detail-window">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs text-gray-600 truncate">{{ w.label }}</span>
                <span class="flex items-center gap-2 shrink-0">
                  <span
                    v-if="hasResetTime(w.resetAt)"
                    class="detail-reset"
                    :title="`${t('quota.account.resetAt')}：${w.resetAt}`"
                  >
                    <RotateCcw class="w-3 h-3 shrink-0" aria-hidden="true" />
                    <span class="detail-reset-text">{{ w.resetAt }}</span>
                  </span>
                  <span class="text-xs text-gray-500">{{ w.detail || `${w.percent.toFixed(0)}%` }}</span>
                </span>
              </div>
              <a-progress
                :percent="Math.min(100, Math.round(w.percent))"
                :stroke-color="progressColor(w.status)"
                :show-info="false"
                size="small"
              />
            </div>
          </div>
        </section>

        <!-- 余额明细 -->
        <section v-if="snapshot.balances.length" class="detail-section">
          <div class="section-title">
            <Coins class="w-3.5 h-3.5 text-primary-500" aria-hidden="true" />
            {{ t('quota.account.balances') }}
          </div>
          <div class="stat-list">
            <div
              v-for="b in snapshot.balances"
              :key="b.label"
              class="detail-balance-row"
              :class="b.muted ? 'text-gray-400' : 'text-gray-600'"
            >
              <span class="truncate">{{ b.label }}</span>
              <span class="font-medium shrink-0 ml-3">{{ b.value }}</span>
            </div>
          </div>
        </section>

        <!-- 用量统计 -->
        <section v-if="snapshot.stats.length" class="detail-section">
          <div class="section-title">
            <BarChart3 class="w-3.5 h-3.5 text-primary-500" aria-hidden="true" />
            {{ t('quota.account.stats') }}
          </div>
          <div class="stat-list">
            <div v-for="s in snapshot.stats" :key="s.label" class="detail-stat-row text-gray-500">
              <span class="truncate">{{ s.label }}</span>
              <span class="font-medium shrink-0 ml-3 max-w-[60%] truncate" :title="s.value">{{ s.value }}</span>
            </div>
          </div>
        </section>

        <div v-if="snapshot.summary" class="detail-summary">{{ snapshot.summary }}</div>

        <div
          v-if="
            !snapshot.windows.length &&
            !snapshot.balances.length &&
            !snapshot.stats.length &&
            !snapshot.summary &&
            !snapshot.error
          "
          class="detail-empty"
        >
          {{ t('quota.account.detailEmpty') }}
        </div>

        <div v-if="snapshot.error" class="detail-error">{{ snapshot.error }}</div>
      </template>

      <div v-else class="detail-empty">
        {{ loading ? t('quota.account.loading') : t('quota.account.queryHint') }}
      </div>
    </div>

    <template #footer>
      <div class="flex items-center justify-between gap-3">
        <span class="text-[11px] text-gray-400 truncate">{{ updateTimeText }}</span>
        <a-button @click="handleCancel">{{ t('quota.account.close') }}</a-button>
      </div>
    </template>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { BarChart3, Coins, Gauge, RotateCcw, TrendingUp } from 'lucide-vue-next'
import { testActionSet, testActionUnset } from '@quotapanel/ui/src/utils/test'
import { main } from '../../api/main'
import type { QuotaAccount, QuotaHistoryPoint, QuotaSnapshot } from '../../api/main'
import {
  formatDateTime,
  hasResetTime,
  resolveSnapshotStatus,
  statusColor,
  statusTagColor,
  statusTextKey,
} from '../../utils/format'

const { t } = useI18n()

const props = defineProps<{
  open: boolean
  account?: QuotaAccount | null
  snapshot?: QuotaSnapshot
  loading?: boolean
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
}>()

function handleCancel() {
  emit('update:open', false)
}

const updateTimeText = computed(() => {
  const snapshot = props.snapshot
  if (snapshot?.error && !snapshot.stale) {
    return t('quota.account.queryFailedAt', { time: formatDateTime(snapshot.updatedAt) })
  }
  if (snapshot?.updatedAt) return t('quota.account.updatedAt', { time: formatDateTime(snapshot.updatedAt) })
  if (props.account?.updatedAt)
    return t('quota.account.accountUpdatedAt', { time: formatDateTime(props.account.updatedAt) })
  return '-'
})

// 标题已展示账号名，头部只显示「供应商 · 套餐」（同名时去重），避免重复。
const subtitle = computed(() => {
  const provider = props.account?.providerName?.trim() || ''
  const plan = props.snapshot?.plan?.trim() || ''
  const merged = !plan || plan === provider ? provider : `${provider} · ${plan}`
  return merged || props.account?.name || ''
})

const currentStatus = computed(() => resolveSnapshotStatus(props.snapshot))
const isStale = computed(() => Boolean(props.snapshot?.stale))

const tagColor = computed(() => statusTagColor(currentStatus.value))

const tagLabel = computed(() => {
  if (!props.snapshot) return t('quota.account.notQueried')
  return t(`quota.account.${statusTextKey(currentStatus.value)}`)
})

function progressColor(status: string): string {
  return statusColor(status)
}

// ── 额度历史 sparkline ────────────────────────────────────────────────
const CHART_WIDTH = 300
const CHART_HEIGHT = 72
const CHART_PAD = 6

const historyPoints = ref<QuotaHistoryPoint[]>([])
const historyLoading = ref(false)
let historySeq = 0

watch(
  () => [props.open, props.account?.id] as const,
  ([open, id]) => {
    if (!open || !id) {
      // 关闭弹窗时让在途请求失效，避免旧结果回填到已关闭（或已切换账号）的弹窗。
      historySeq++
      historyPoints.value = []
      historyLoading.value = false
      return
    }
    const seq = ++historySeq
    historyLoading.value = true
    main
      .Call('quota.getHistory', { accountId: id, days: 30 })
      .then((points) => {
        if (seq === historySeq) historyPoints.value = points ?? []
      })
      .catch(() => {
        if (seq === historySeq) historyPoints.value = []
      })
      .finally(() => {
        if (seq === historySeq) historyLoading.value = false
      })
  },
  { immediate: true }
)

// 纵轴按 0~100% 映射，保证不同账号之间口径一致。
const sparkline = computed(() => {
  const points = historyPoints.value
  if (!points.length) return null
  const count = points.length
  const y = (percent: number) => {
    const value = Math.min(100, Math.max(0, percent))
    return CHART_PAD + (1 - value / 100) * (CHART_HEIGHT - CHART_PAD * 2)
  }
  const dots = points.map((point, index) => ({
    x: count === 1 ? CHART_WIDTH / 2 : (index / (count - 1)) * CHART_WIDTH,
    y: y(point.maxPercent),
    label: `${formatDateTime(point.capturedAt)} · ${Math.round(point.maxPercent)}%`,
  }))
  const line = dots.map((dot) => `${dot.x.toFixed(1)},${dot.y.toFixed(1)}`).join(' ')
  const area = `${dots
    .map((dot, index) => `${index === 0 ? 'M' : 'L'}${dot.x.toFixed(1)},${dot.y.toFixed(1)}`)
    .join(' ')} L${dots[count - 1].x.toFixed(1)},${CHART_HEIGHT} L${dots[0].x.toFixed(1)},${CHART_HEIGHT} Z`
  return { line, area, dots }
})

const historyPeak = computed(() => {
  if (!historyPoints.value.length) return null
  return Math.round(Math.max(...historyPoints.value.map((point) => point.maxPercent)))
})

const historyRange = computed(() => {
  const points = historyPoints.value
  if (!points.length) return null
  return {
    start: formatDateTime(points[0].capturedAt),
    end: formatDateTime(points[points.length - 1].capturedAt),
  }
})

onMounted(() => {
  testActionSet('QuotaAccount.getHistoryState', () => ({
    loading: historyLoading.value,
    count: historyPoints.value.length,
    peak: historyPeak.value,
    rendered: Boolean(document.querySelector('.quota-detail .history-svg')),
  }))
})

onUnmounted(() => {
  testActionUnset(['QuotaAccount.getHistoryState'])
})
</script>

<style scoped>
.quota-detail {
  overflow-x: hidden;
}

.detail-head {
  padding: 12px;
  border-radius: 12px;
  background: #f8fafc;
  border: 1px solid #eef2f6;
}

.detail-error {
  margin-top: 12px;
  font-size: 12px;
  color: #dc2626;
  background: #fef2f2;
  border-radius: 10px;
  padding: 10px 12px;
  word-break: break-all;
  overflow-wrap: anywhere;
}

.detail-section {
  margin-top: 16px;
}

/* 额度窗口两列排布，宽屏下更紧凑，避免单列进度条过长 */
.detail-windows {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 12px 24px;
}

.detail-window {
  min-width: 0;
}

/* 重置时间与窗口标签同行展示，仅保留图标 + 时间，完整文案在 title 中 */
.detail-reset {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  min-width: 0;
  font-size: 10px;
  color: #9ca3af;
}

.detail-reset-text {
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}

.section-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  color: #374151;
  margin-bottom: 8px;
}

.stat-list {
  border-radius: 12px;
  border: 1px solid #eef2f6;
  overflow: hidden;
}

.detail-balance-row,
.detail-stat-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  padding: 8px 12px;
  background: #fff;
}

.detail-balance-row + .detail-balance-row,
.detail-stat-row + .detail-stat-row {
  border-top: 1px solid #f3f4f6;
}

.detail-summary {
  margin-top: 16px;
  font-size: 12px;
  color: var(--token-primary-600);
  background: #f0f9f9;
  border-radius: 10px;
  padding: 10px 12px;
  word-break: break-word;
}

/* 额度历史：峰值右对齐，趋势图复用主色 token，深浅色自动跟随 */
.history-peak {
  margin-left: auto;
  font-size: 11px;
  font-weight: 500;
  color: var(--token-neutral-400);
  font-variant-numeric: tabular-nums;
}

.history-chart {
  border-radius: 12px;
  border: 1px solid var(--token-neutral-200);
  background: var(--token-surface);
  padding: 8px 10px 6px;
}

.history-svg {
  display: block;
  width: 100%;
  height: 72px;
}

.history-line {
  fill: none;
  stroke: var(--token-primary-500);
  stroke-width: 1.5;
  stroke-linejoin: round;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}

.history-area {
  fill: rgba(var(--token-primary-rgb), 0.12);
  stroke: none;
}

.history-dot {
  stroke: var(--token-primary-500);
  stroke-width: 3;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}

.history-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 72px;
  font-size: 12px;
  color: var(--token-neutral-400);
}

.history-axis {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  margin-top: 4px;
  font-size: 10px;
  color: var(--token-neutral-400);
  font-variant-numeric: tabular-nums;
}

.detail-empty {
  text-align: center;
  font-size: 12px;
  color: #9ca3af;
  padding: 24px 0;
}

:global(.dark .quota-detail .detail-head) {
  background: #111827;
  border-color: #374151;
}
:global(.dark .quota-detail .text-gray-900) {
  color: #f9fafb;
}
:global(.dark .quota-detail .text-gray-600),
:global(.dark .quota-detail .text-gray-500) {
  color: #d1d5db;
}
:global(.dark .quota-detail .text-gray-400) {
  color: #9ca3af;
}
:global(.dark .quota-detail .section-title) {
  color: #e5e7eb;
}
:global(.dark .quota-detail .stat-list) {
  border-color: #374151;
}
:global(.dark .quota-detail .detail-balance-row),
:global(.dark .quota-detail .detail-stat-row) {
  background: #1f2937;
}
:global(.dark .quota-detail .detail-balance-row + .detail-balance-row),
:global(.dark .quota-detail .detail-stat-row + .detail-stat-row) {
  border-top-color: #374151;
}
:global(.dark .quota-detail .detail-summary) {
  background: rgba(var(--token-primary-rgb), 0.14);
  color: var(--token-primary-700);
}
:global(.dark .quota-detail .history-chart) {
  background: var(--token-panel);
  border-color: var(--token-neutral-700);
}
</style>
