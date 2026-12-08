import { date, string, type Column, type Row } from './PageParts'
import type { ListQuerySpec } from './ListQuery'

const orderTypes = {
  OrderType_DepositToBalance: '在线充值', OrderType_PurchaseByBalance: '余额购买或续费', OrderType_Accounting: '手工记账',
}
const affiliateTypes = {
  AffiliateLogType_Commission: '邀请返佣', AffiliateLogType_Accounting: '手工记账', AffiliateLogType_Deposit: '划转至余额',
}
const statuses = { OrderStatus_Open: '待支付', OrderStatus_Finished: '已完成', OrderStatus_Closed: '已关闭' }
const legacyStatuses: Record<string, string> = { open: statuses.OrderStatus_Open, paid: statuses.OrderStatus_Finished, closed: statuses.OrderStatus_Closed, '': statuses.OrderStatus_Finished }
const options = (labels: Record<string, string>, placeholder: string) => [
  { value: '', label: placeholder }, ...Object.entries(labels).map(([value, label]) => ({ value, label })),
]
const label = (map: Record<string, string>, value: unknown) => Object.hasOwn(map, string(value)) ? map[string(value)] : string(value, '—')

const ledgerColumns = (types: Record<string, string>): Column[] => [
  { key: 'message', label: '说明' }, { key: 'amount', label: '金额（元）' },
  { key: 'type', label: '类型', render: row => label(types, row.type) },
  { key: 'status', label: '状态', render: row => label({ ...statuses, ...legacyStatuses }, row.status) },
]

export const orderColumns: Column[] = [
  { key: 'order_no', label: '订单号' }, ...ledgerColumns({ ...orderTypes, redeem: orderTypes.OrderType_PurchaseByBalance, '': orderTypes.OrderType_PurchaseByBalance }),
  { key: 'open_time', label: '创建时间', render: row => date(row.open_time || row.created_at) },
  { key: 'paid_time', label: '支付时间', render: row => date(row.paid_time) },
]
export const affColumns: Column[] = [
  { key: 'id', label: '编号' }, ...ledgerColumns(affiliateTypes),
  { key: 'created_at', label: '创建时间', render: row => date(row.created_at) },
]
export const ledgerOwnerColumn: Column = {
  key: 'username', label: '用户', render: row => `${string(row.username, '—')} (#${string(row.uid, '—')})`,
}
export const isOpenOrder = (row: Row) => ['OrderStatus_Open', 'open'].includes(string(row.status))

export function ledgerQuery(kind: 'order' | 'affiliate', admin = false): ListQuerySpec {
  const order = kind === 'order'
  return {
    encodedFilters: true,
    pageSizeKey: `${admin ? 'admin' : 'user'}-${kind}`,
    search: [
      ...(order ? [{ key: 'order_no', label: '搜索订单号' }] : []),
      ...(admin ? [{ key: 'uid', label: '按用户 ID 筛选', digits: true }] : []),
      { key: 'message', label: '搜索说明' }, { key: 'amount', label: '搜索金额' },
    ],
    selects: [
      { key: 'type', label: order ? '订单类型' : '返佣类型', options: options(order ? orderTypes : affiliateTypes, '全部类型'), multiple: true },
      { key: 'status', label: order ? '订单状态' : '返佣状态', options: options(statuses, '全部状态'), multiple: true },
    ],
    sortLabel: order ? '订单排序' : '返佣排序',
    sorts: [
      { value: 'id:1', label: order ? '最新订单优先' : '最新记录优先' }, { value: 'id:0', label: order ? '最早订单优先' : '最早记录优先' },
      { value: 'open_time:1', label: '创建时间从新到旧' }, { value: 'open_time:0', label: '创建时间从旧到新' },
      ...(order ? [{ value: 'paid_time:1', label: '支付时间从新到旧' }, { value: 'paid_time:0', label: '支付时间从旧到新' }] : []),
      { value: 'amount:1', label: '金额从高到低' }, { value: 'amount:0', label: '金额从低到高' },
    ],
  }
}
