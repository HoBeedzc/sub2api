import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AffiliateRebateRevokeDialog from '../AffiliateRebateRevokeDialog.vue'
import type { AffiliateRebateRecord, AffiliateRevokeResult } from '@/api/admin/affiliates'

const { revokeRebate, showError, showSuccess, showInfo } = vi.hoisted(() => ({
  revokeRebate: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  showInfo: vi.fn(),
}))

vi.mock('@/api/admin/affiliates', () => ({
  affiliatesAPI: { revokeRebate },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showSuccess, showInfo }),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key} ${JSON.stringify(params)}` : key,
    }),
  }
})

const BaseDialogStub = {
  props: ['show', 'title'],
  emits: ['close'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
}

function rebateRecord(overrides: Partial<AffiliateRebateRecord> = {}): AffiliateRebateRecord {
  return {
    ledger_id: 9,
    order_id: 5,
    out_trade_no: 'sub2_rebate',
    inviter_id: 1,
    inviter_email: 'inviter@example.com',
    inviter_username: 'inviter',
    invitee_id: 2,
    invitee_email: 'invitee@example.com',
    invitee_username: 'invitee',
    order_amount: 100,
    pay_amount: 106,
    rebate_amount: 20,
    payment_type: 'alipay',
    order_status: 'COMPLETED',
    created_at: '2026-12-10T08:00:00Z',
    revoked_at: null,
    revoked_by: null,
    revoke_reason: null,
    frozen: false,
    revocable_amount: 20,
    ...overrides,
  }
}

function revokeResult(overrides: Partial<AffiliateRevokeResult> = {}): AffiliateRevokeResult {
  return {
    ledger_id: 9,
    user_id: 1,
    amount: 20,
    deducted_amount: 20,
    unrecovered_amount: 0,
    available_quota_after: 0,
    frozen_quota_after: 0,
    history_quota_after: 80,
    revoked_at: '2026-12-11T08:00:00Z',
    ...overrides,
  }
}

function mountDialog(record: AffiliateRebateRecord) {
  return mount(AffiliateRebateRevokeDialog, {
    props: { show: true, record },
    global: { stubs: { BaseDialog: BaseDialogStub } },
  })
}

async function submit(wrapper: VueWrapper) {
  revokeRebate.mockResolvedValue(revokeResult())
  await wrapper.get('[data-test="revoke-submit"]').trigger('click')
  await flushPromises()
}

describe('AffiliateRebateRevokeDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('revokes the clicked ledger with the trimmed reason and reports what was deducted', async () => {
    const wrapper = mountDialog(rebateRecord())
    expect(wrapper.get('[data-test="revoke-rebate-amount"]').text()).toBe('$20.00')
    expect(wrapper.get('[data-test="revoke-deduct-amount"]').text()).toBe('$20.00')
    expect(wrapper.find('[data-test="revoke-unrecovered-hint"]').exists()).toBe(false)

    await wrapper.get('[data-test="revoke-reason"]').setValue('  开票订单不返利  ')
    await submit(wrapper)

    expect(revokeRebate).toHaveBeenCalledWith(9, { reason: '开票订单不返利' })
    expect(showSuccess).toHaveBeenCalledWith(
      'admin.affiliates.revoke.success {"amount":"$20.00","deducted":"$20.00","unrecovered":"$0.00"}',
    )
    expect(wrapper.emitted('success')?.[0]?.[0]).toMatchObject({ ledger_id: 9 })
  })

  it('omits the reason when the admin leaves it blank', async () => {
    const wrapper = mountDialog(rebateRecord({ ledger_id: 12, rebate_amount: 12.34567891, revocable_amount: 12.34567891 }))
    expect(wrapper.get('[data-test="revoke-deduct-amount"]').text()).toBe('$12.34567891')

    await submit(wrapper)

    expect(revokeRebate).toHaveBeenCalledWith(12, { reason: undefined })
  })

  it('warns about the part already paid out and reports it as unrecovered', async () => {
    const wrapper = mountDialog(rebateRecord({ revocable_amount: 8 }))
    expect(wrapper.get('[data-test="revoke-deduct-amount"]').text()).toBe('$8.00')
    expect(wrapper.get('[data-test="revoke-unrecovered-hint"]').text()).toBe(
      'admin.affiliates.revoke.unrecoveredHint {"amount":"$12.00"}',
    )

    revokeRebate.mockResolvedValue(revokeResult({ deducted_amount: 8, unrecovered_amount: 12 }))
    await wrapper.get('[data-test="revoke-submit"]').trigger('click')
    await flushPromises()

    expect(showSuccess).toHaveBeenCalledWith(
      'admin.affiliates.revoke.successPartial {"amount":"$20.00","deducted":"$8.00","unrecovered":"$12.00"}',
    )
  })

  it('caps the deductible amount at the rebate amount', () => {
    const wrapper = mountDialog(rebateRecord({ revocable_amount: 25 }))
    expect(wrapper.get('[data-test="revoke-deduct-amount"]').text()).toBe('$20.00')
    expect(wrapper.find('[data-test="revoke-unrecovered-hint"]').exists()).toBe(false)
  })

  it('treats a rebate revoked meanwhile as done so the list refreshes', async () => {
    const wrapper = mountDialog(rebateRecord())
    revokeRebate.mockRejectedValue({ status: 409, reason: 'AFFILIATE_REBATE_ALREADY_REVOKED', message: 'already revoked' })

    await wrapper.get('[data-test="revoke-submit"]').trigger('click')
    await flushPromises()

    expect(showInfo).toHaveBeenCalledWith('admin.affiliates.revoke.alreadyRevoked')
    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.emitted('success')?.[0]?.[0]).toBeNull()
  })

  it('shows the backend error and stays open for other failures', async () => {
    const wrapper = mountDialog(rebateRecord())
    revokeRebate.mockRejectedValue({ status: 404, reason: 'AFFILIATE_REBATE_NOT_FOUND', message: 'not found' })

    await wrapper.get('[data-test="revoke-submit"]').trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('admin.affiliates.errors.AFFILIATE_REBATE_NOT_FOUND {}')
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('success')).toBeUndefined()
  })

  it('clears the reason when reopened for another rebate', async () => {
    const wrapper = mountDialog(rebateRecord())
    await wrapper.get('[data-test="revoke-reason"]').setValue('上一笔的原因')

    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, record: rebateRecord({ ledger_id: 10 }) })

    expect((wrapper.get('[data-test="revoke-reason"]').element as HTMLInputElement).value).toBe('')
  })
})
