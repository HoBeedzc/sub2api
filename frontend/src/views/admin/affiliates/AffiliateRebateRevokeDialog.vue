<template>
  <BaseDialog
    :show="show"
    :title="t('admin.affiliates.revoke.title')"
    width="normal"
    @close="handleClose"
  >
    <form class="space-y-4" @submit.prevent="submit">
      <div
        class="rounded-lg border border-gray-100 bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-800"
      >
        <dl class="space-y-1 text-sm">
          <div class="flex items-start justify-between gap-3">
            <dt class="shrink-0 text-gray-500 dark:text-dark-400">{{ t('admin.affiliates.records.inviter') }}</dt>
            <dd class="min-w-0 break-all text-right">
              <span class="font-mono text-gray-500 dark:text-dark-400">#{{ record.inviter_id }}</span>
              <span class="ml-1 font-medium text-gray-900 dark:text-white">{{ record.inviter_email || '-' }}</span>
            </dd>
          </div>
          <div class="flex items-start justify-between gap-3">
            <dt class="shrink-0 text-gray-500 dark:text-dark-400">{{ t('admin.affiliates.records.invitee') }}</dt>
            <dd class="min-w-0 break-all text-right">
              <template v-if="record.invitee_id != null">
                <span class="font-mono text-gray-500 dark:text-dark-400">#{{ record.invitee_id }}</span>
                <span class="ml-1 font-medium text-gray-900 dark:text-white">{{ record.invitee_email || '-' }}</span>
              </template>
              <template v-else>-</template>
            </dd>
          </div>
          <div class="flex items-start justify-between gap-3">
            <dt class="shrink-0 text-gray-500 dark:text-dark-400">{{ t('admin.affiliates.records.order') }}</dt>
            <dd class="min-w-0 break-all text-right font-mono text-gray-900 dark:text-white">
              <template v-if="record.order_id != null">#{{ record.order_id }}</template>
              <template v-else>-</template>
            </dd>
          </div>
          <div class="flex items-start justify-between gap-3">
            <dt class="shrink-0 text-gray-500 dark:text-dark-400">{{ t('admin.affiliates.records.rebateAmount') }}</dt>
            <dd class="font-semibold text-emerald-600 dark:text-emerald-400" data-test="revoke-rebate-amount">
              ${{ formatPreciseAmount(rebateAmount) }}
            </dd>
          </div>
          <div class="flex items-start justify-between gap-3">
            <dt class="shrink-0 text-gray-500 dark:text-dark-400">{{ t('admin.affiliates.revoke.deductAmount') }}</dt>
            <dd class="font-semibold text-gray-900 dark:text-white" data-test="revoke-deduct-amount">
              ${{ formatPreciseAmount(revocableAmount) }}
            </dd>
          </div>
        </dl>
      </div>

      <div
        v-if="unrecoveredAmount > 0"
        class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800 dark:border-amber-700/50 dark:bg-amber-900/20 dark:text-amber-300"
        data-test="revoke-unrecovered-hint"
      >
        {{ t('admin.affiliates.revoke.unrecoveredHint', { amount: `$${formatPreciseAmount(unrecoveredAmount)}` }) }}
      </div>

      <div>
        <label class="input-label" for="affiliate-revoke-reason">{{ t('admin.affiliates.revoke.reason') }}</label>
        <input
          id="affiliate-revoke-reason"
          v-model="reason"
          type="text"
          class="input"
          maxlength="200"
          :placeholder="t('admin.affiliates.revoke.reasonPlaceholder')"
          :disabled="submitting"
          data-test="revoke-reason"
        />
        <p class="input-hint">{{ t('admin.affiliates.revoke.reasonHint') }}</p>
      </div>

      <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800 dark:border-amber-700/50 dark:bg-amber-900/20 dark:text-amber-300">
        {{ t('admin.affiliates.revoke.warning') }}
      </div>
    </form>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="handleClose">
          {{ t('common.cancel') }}
        </button>
        <button
          type="button"
          class="btn btn-danger"
          :disabled="submitting"
          data-test="revoke-submit"
          @click="submit"
        >
          {{ submitting ? t('admin.affiliates.revoke.submitting') : t('admin.affiliates.revoke.submit') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores/app'
import { affiliatesAPI, type AffiliateRebateRecord, type AffiliateRevokeResult } from '@/api/admin/affiliates'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'

const props = defineProps<{
  show: boolean
  record: AffiliateRebateRecord
}>()

const emit = defineEmits<{
  close: []
  success: [result: AffiliateRevokeResult | null]
}>()

// 返利额度按 8 位小数记账，金额比较在同一精度上进行。
const LEDGER_SCALE = 1e8

const { t } = useI18n()
const appStore = useAppStore()

const reason = ref('')
const submitting = ref(false)

const rebateAmount = computed(() => Math.round(Number(props.record.rebate_amount || 0) * LEDGER_SCALE) / LEDGER_SCALE)
const revocableAmount = computed(() => {
  const value = Number(props.record.revocable_amount)
  if (!Number.isFinite(value) || value <= 0) return 0
  return Math.min(Math.round(value * LEDGER_SCALE) / LEDGER_SCALE, rebateAmount.value)
})
// 已转入余额或已提现、无法从返利额度扣回的部分。
const unrecoveredAmount = computed(() => Math.max(rebateAmount.value - revocableAmount.value, 0))

function formatPreciseAmount(value: number): string {
  const [intPart, fraction = ''] = Number(value || 0).toFixed(8).replace(/0+$/, '').split('.')
  return `${intPart}.${fraction.padEnd(2, '0')}`
}

function resetForm() {
  reason.value = ''
  submitting.value = false
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

async function submit() {
  if (submitting.value) return
  submitting.value = true
  try {
    const result = await affiliatesAPI.revokeRebate(props.record.ledger_id, { reason: reason.value.trim() || undefined })
    const messageKey = result.unrecovered_amount > 0 ? 'admin.affiliates.revoke.successPartial' : 'admin.affiliates.revoke.success'
    appStore.showSuccess(
      t(messageKey, {
        amount: `$${formatPreciseAmount(result.amount)}`,
        deducted: `$${formatPreciseAmount(result.deducted_amount)}`,
        unrecovered: `$${formatPreciseAmount(result.unrecovered_amount)}`,
      }),
    )
    emit('success', result)
  } catch (error) {
    if (extractApiErrorCode(error) === 'AFFILIATE_REBATE_ALREADY_REVOKED') {
      // 请求重试或被其他管理员抢先：这笔返利已是取消状态，按完成处理并刷新列表。
      appStore.showInfo(t('admin.affiliates.revoke.alreadyRevoked'))
      emit('success', null)
      return
    }
    appStore.showError(extractI18nErrorMessage(error, t, 'admin.affiliates.errors', t('common.error')))
  } finally {
    submitting.value = false
  }
}

watch(
  () => props.show,
  (show) => {
    if (show) resetForm()
  },
  { immediate: true },
)
</script>
