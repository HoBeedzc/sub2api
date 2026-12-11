import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AdminAffiliateRecordsTable from '../AdminAffiliateRecordsTable.vue'

const { listInviteRecords, listRebateRecords, listTransferRecords, getUserOverview } = vi.hoisted(() => ({
  listInviteRecords: vi.fn(),
  listRebateRecords: vi.fn(),
  listTransferRecords: vi.fn(),
  getUserOverview: vi.fn(),
}))

vi.mock('@/api/admin/affiliates', () => {
  const affiliatesAPI = { listInviteRecords, listRebateRecords, listTransferRecords, getUserOverview }
  return { affiliatesAPI, default: affiliatesAPI }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const TablePageLayoutStub = {
  template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>',
}

const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <table>
      <tr v-for="(row, index) in data" :key="index" :data-test="'row-' + index">
        <td v-for="column in columns" :key="column.key" :data-test="'cell-' + column.key">
          <slot :name="'cell-' + column.key" :row="row" />
        </td>
      </tr>
    </table>
  `,
}

const WithdrawDialogStub = {
  name: 'AffiliateOfflineWithdrawDialog',
  props: ['show'],
  emits: ['close', 'success'],
  template: '<div data-test="withdraw-dialog" :data-show="String(show)" />',
}

const RevokeDialogStub = {
  name: 'AffiliateRebateRevokeDialog',
  props: ['show', 'record'],
  emits: ['close', 'success'],
  template: '<div data-test="revoke-dialog" :data-show="String(show)" :data-ledger="record ? String(record.ledger_id) : \'\'" />',
}

function mountTable(type: 'invites' | 'rebates' | 'transfers') {
  return mount(AdminAffiliateRecordsTable, {
    props: { type },
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        Icon: true,
        OrderStatusBadge: true,
        BaseDialog: true,
        AffiliateOfflineWithdrawDialog: WithdrawDialogStub,
        AffiliateRebateRevokeDialog: RevokeDialogStub,
      },
    },
  })
}

function page<T>(items: T[]) {
  return { items, total: items.length, page: 1, page_size: 20, pages: 1 }
}

describe('AdminAffiliateRecordsTable', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('renders non-order rebate accruals with empty order fields', async () => {
    listRebateRecords.mockResolvedValue(page([
      {
        order_id: null,
        out_trade_no: '',
        inviter_id: 1,
        inviter_email: 'inviter@example.com',
        inviter_username: 'inviter',
        invitee_id: 2,
        invitee_email: 'invitee@example.com',
        invitee_username: 'invitee',
        order_amount: null,
        pay_amount: null,
        rebate_amount: 2,
        payment_type: '',
        order_status: '',
        created_at: '2026-09-17T08:00:00Z',
      },
    ]))

    const wrapper = mountTable('rebates')
    await flushPromises()

    const row = wrapper.get('[data-test="row-0"]')
    expect(row.get('[data-test="cell-order"]').text()).toBe('-')
    expect(row.get('[data-test="cell-order_amount"]').text()).toBe('-')
    expect(row.get('[data-test="cell-pay_amount"]').text()).toBe('-')
    expect(row.get('[data-test="cell-payment_type"]').text()).toBe('-')
    expect(row.get('[data-test="cell-order_status"]').text()).toBe('-')
    expect(row.get('[data-test="cell-rebate_amount"]').text()).toBe('$2.00')
    expect(wrapper.find('[data-test="affiliate-withdraw-open"]').exists()).toBe(false)
  })

  it('lists offline withdrawals next to balance transfers with their type', async () => {
    listTransferRecords.mockResolvedValue(page([
      {
        ledger_id: 11,
        action: 'withdraw',
        user_id: 42,
        user_email: 'inviter@example.com',
        username: 'inviter',
        amount: 12.5,
        balance_after: 5.5,
        available_quota_after: 7.5,
        frozen_quota_after: 0,
        history_quota_after: 30,
        snapshot_available: true,
        created_at: '2026-09-17T08:00:00Z',
      },
      {
        ledger_id: 10,
        action: 'transfer',
        user_id: 42,
        user_email: 'inviter@example.com',
        username: 'inviter',
        amount: 3,
        balance_after: 5.5,
        available_quota_after: 20,
        frozen_quota_after: 0,
        history_quota_after: 30,
        snapshot_available: true,
        created_at: '2026-09-16T08:00:00Z',
      },
    ]))

    const wrapper = mountTable('transfers')
    await flushPromises()

    const withdrawRow = wrapper.get('[data-test="row-0"]')
    expect(withdrawRow.get('[data-test="cell-action"]').text()).toBe('admin.affiliates.outflowTypes.withdraw')
    expect(withdrawRow.get('[data-test="cell-amount"]').text()).toBe('$12.50')

    const transferRow = wrapper.get('[data-test="row-1"]')
    expect(transferRow.get('[data-test="cell-action"]').text()).toBe('admin.affiliates.outflowTypes.transfer')
  })

  it('opens the offline withdrawal dialog and reloads the first page after recording', async () => {
    listTransferRecords.mockResolvedValue(page([]))

    const wrapper = mountTable('transfers')
    await flushPromises()
    expect(listTransferRecords).toHaveBeenCalledTimes(1)

    const button = wrapper.get('[data-test="affiliate-withdraw-open"]')
    expect(button.text()).toBe('admin.affiliates.withdraw.button')
    await button.trigger('click')
    expect(wrapper.get('[data-test="withdraw-dialog"]').attributes('data-show')).toBe('true')

    wrapper.findComponent(WithdrawDialogStub).vm.$emit('success', { ledger_id: 12 })
    await flushPromises()

    expect(wrapper.get('[data-test="withdraw-dialog"]').attributes('data-show')).toBe('false')
    expect(listTransferRecords).toHaveBeenCalledTimes(2)
    expect(listTransferRecords.mock.calls[1][0]).toMatchObject({ page: 1 })
  })

  function rebateRecord(overrides: Record<string, unknown>) {
    return {
      ledger_id: 31,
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

  it('lists active rebates as revocable and revoked ones without the revoke action', async () => {
    listRebateRecords.mockResolvedValue(page([
      rebateRecord({ ledger_id: 31, revoked_at: '2026-12-11T08:00:00Z', revoked_by: 7, revoke_reason: '开票订单', revocable_amount: null }),
      rebateRecord({ ledger_id: 30, revocable_amount: 8 }),
    ]))

    const wrapper = mountTable('rebates')
    await flushPromises()

    const revokedRow = wrapper.get('[data-test="row-0"]')
    expect(revokedRow.get('[data-test="cell-status"]').text()).toBe('admin.affiliates.rebateStatus.revoked')
    expect(revokedRow.get('[data-test="affiliate-rebate-amount-revoked"]').text()).toBe('$20.00')
    expect(revokedRow.find('[data-test="affiliate-revoke-open"]').exists()).toBe(false)

    const activeRow = wrapper.get('[data-test="row-1"]')
    expect(activeRow.get('[data-test="cell-status"]').text()).toBe('admin.affiliates.rebateStatus.active')
    expect(activeRow.find('[data-test="affiliate-rebate-amount-revoked"]').exists()).toBe(false)
    expect(activeRow.get('[data-test="cell-rebate_amount"]').text()).toBe('$20.00')
    expect(activeRow.get('[data-test="affiliate-revoke-open"]').text()).toBe('admin.affiliates.revoke.button')
  })

  it('opens the revoke dialog for the clicked rebate and reloads the first page after revoking', async () => {
    listRebateRecords.mockResolvedValue(page([
      rebateRecord({ ledger_id: 31 }),
      rebateRecord({ ledger_id: 30 }),
    ]))

    const wrapper = mountTable('rebates')
    await flushPromises()
    expect(listRebateRecords).toHaveBeenCalledTimes(1)

    await wrapper.get('[data-test="row-1"] [data-test="affiliate-revoke-open"]').trigger('click')

    const dialog = wrapper.get('[data-test="revoke-dialog"]')
    expect(dialog.attributes('data-show')).toBe('true')
    expect(dialog.attributes('data-ledger')).toBe('30')

    wrapper.findComponent(RevokeDialogStub).vm.$emit('success', null)
    await flushPromises()

    expect(wrapper.find('[data-test="revoke-dialog"]').exists()).toBe(false)
    expect(listRebateRecords).toHaveBeenCalledTimes(2)
    expect(listRebateRecords.mock.calls[1][0]).toMatchObject({ page: 1 })
  })

  it('sorts by status through the shared sort state', async () => {
    listRebateRecords.mockResolvedValue(page([]))
    localStorage.setItem('admin-affiliate-rebates-table-sort', JSON.stringify({ key: 'status', order: 'desc' }))

    mountTable('rebates')
    await flushPromises()

    expect(listRebateRecords.mock.calls[0][0]).toMatchObject({ sort_by: 'status', sort_order: 'desc' })
  })
})
