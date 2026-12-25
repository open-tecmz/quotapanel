<template>
  <a-modal
    :open="open"
    :title="t('quota.account.exportTitle')"
    :footer="null"
    width="min(560px, 92vw)"
    @cancel="close"
  >
    <p class="export-hint">{{ t('quota.account.exportHint') }}</p>
    <p class="export-note">{{ t('quota.account.exportBrowserNote') }}</p>
    <a-checkbox v-model:checked="includeKeys" class="export-checkbox">
      {{ t('quota.account.exportIncludeKeys') }}
    </a-checkbox>
    <a-alert
      v-if="includeKeys"
      type="warning"
      show-icon
      class="export-warning"
      :message="t('quota.account.exportKeysWarning')"
    />
    <div class="export-actions">
      <a-button @click="close">{{ t('quota.account.cancel') }}</a-button>
      <a-button type="primary" :loading="exporting" @click="emit('export', includeKeys)">
        <span class="inline-flex items-center gap-1">
          <Download class="w-4 h-4" aria-hidden="true" />
          {{ t('quota.account.exportConfirm') }}
        </span>
      </a-button>
    </div>
  </a-modal>
</template>

<script setup lang="ts">
import { Download } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()

const props = defineProps<{
  open: boolean
  exporting: boolean
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  export: [includeKeys: boolean]
}>()

// 每次打开都从「不含 Key」开始，避免沿用上一次的勾选。
const includeKeys = ref(false)
watch(
  () => props.open,
  (value) => {
    if (value) includeKeys.value = false
  },
)

function close() {
  emit('update:open', false)
}
</script>

<style scoped>
.export-hint {
  margin: 0 0 8px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--token-neutral-700);
}

.export-note {
  margin: 0 0 14px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--token-neutral-400);
}

.export-checkbox {
  display: block;
  margin-bottom: 10px;
}

.export-warning {
  margin-bottom: 12px;
}

.export-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 4px;
}

:global(.dark .export-hint) {
  color: var(--token-neutral-300);
}
</style>
