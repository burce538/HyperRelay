import {
  Activity, ArrowLeftRight, Bell, Boxes, CircleGauge, ClipboardList, CreditCard, Gift, Globe2, LayoutDashboard,
  Network, Package, Settings2, ShoppingBag, Ticket, UserRound, UsersRound,
} from 'lucide-react'
import { LoadState, PageTitle, type Context, type Row } from './PageParts'
import { AdminAffiliate, AdminDashboard, AdminOrders, AuditLogs, Plans, RedeemCodes, Settings, UserGroups, Users } from './AdminPages'
import { Devices, LookingGlass, Nodes, Terminal } from './NodePages'
import { Affiliate, Dashboard, Orders, Profile, Shop } from './UserPages'
import { Rules } from './Rules'

export const userRoutes = [
  { route: '/', label: '概览', Icon: LayoutDashboard, render: (context: Context, user: Row) => <Dashboard context={context} user={user} /> },
  { route: '/forward_rules', label: '转发规则', Icon: ArrowLeftRight, render: (context: Context) => <Rules {...context} /> },
  { route: '/device_group', label: '单端隧道', Icon: Network, render: (context: Context, user: Row) => <Devices context={context} admin={false} user={user} /> },
  { route: '/nodes', label: '节点探针', Icon: Activity, render: (context: Context, user: Row) => <Nodes context={context} admin={!!user.admin} userId={Number(user.id)} compact={false} /> },
  { route: '/looking_glass', label: '网络拨测', Icon: Globe2, render: (context: Context) => <LookingGlass context={context} /> },
  { route: '/shop', label: '套餐商城', Icon: ShoppingBag, render: (context: Context) => <Shop context={context} /> },
  { route: '/orders', label: '我的订单', Icon: ClipboardList, render: (context: Context) => <Orders context={context} /> },
  { route: '/afflog', label: '邀请返佣', Icon: Gift, render: (context: Context) => <Affiliate context={context} /> },
  { route: '/userinfo', label: '个人资料', Icon: UserRound, render: (context: Context) => <Profile context={context} /> },
]

export const adminRoutes = [
  { route: '/admin/main', label: '管理概览', Icon: CircleGauge, render: (context: Context) => <AdminDashboard context={context} /> },
  { route: '/admin/users', label: '用户管理', Icon: UsersRound, render: (context: Context) => <Users context={context} /> },
  { route: '/admin/user_group', label: '用户组', Icon: Boxes, render: (context: Context) => <UserGroups context={context} /> },
  { route: '/admin/device_group', label: '设备组管理', Icon: Network, render: (context: Context, user: Row) => <Devices context={context} admin user={user} /> },
  { route: '/admin/plans', label: '套餐管理', Icon: Package, render: (context: Context) => <Plans context={context} /> },
  { route: '/admin/orders', label: '订单管理', Icon: CreditCard, render: (context: Context) => <AdminOrders context={context} /> },
  { route: '/admin/afflog', label: '返佣记录', Icon: Gift, render: (context: Context) => <AdminAffiliate context={context} /> },
  { route: '/admin/redeem', label: '兑换码管理', Icon: Ticket, render: (context: Context) => <RedeemCodes context={context} /> },
  { route: '/admin/settings', label: '系统设置', Icon: Settings2, render: (context: Context) => <Settings context={context} /> },
  { route: '/admin/push_settings', label: '推送设置', Icon: Bell, render: (context: Context) => <Settings context={context} push /> },
]

export function pageFor(path: string, context: Context, user: Row, siteInfo: Row, site: Parameters<typeof LoadState>[0]) {
  if (!user.admin && (path.startsWith('/admin/') || path.startsWith('/terminal/'))) {
    return { label: '访问受限', content: <section className="panel-block section-stack">
      <h1>访问受限</h1><p>此页面需要管理员权限。</p><a className="text-link" href="#/">返回概览</a>
    </section> }
  }
  if (path === '/looking_glass' && siteInfo.allow_looking_glass !== true) {
    return { label: '网络拨测', content: <>
      <PageTitle title="网络拨测" />
      {site.loading || site.error ? <LoadState {...site} /> : <p className="notice">站点未开放网络拨测。</p>}
    </> }
  }
  if (path === '/nodes/compact') return { label: '节点探针', content: <Nodes context={context} admin={!!user.admin} userId={Number(user.id)} compact /> }
  if (path.startsWith('/terminal/')) return { label: '节点终端', content: <Terminal key={path} handle={path.split('/')[2]} context={context} /> }
  if (path === '/admin/audit_logs') return { label: '审计日志', content: <AuditLogs context={context} /> }
  const scopedUser = /^\/admin\/users\/([1-9]\d*)\/rules$/.exec(path)
  if (user.admin && scopedUser) return {
    label: '代管规则', content: <Rules {...context} owner={Number(scopedUser[1])} />,
  }
  const route = [...userRoutes, ...adminRoutes].find(item => item.route === path)
  if (route) return { label: route.label, content: route.render(context, user) }
  return { label: '页面不存在', content: <section className="panel-block section-stack">
    <h1>页面不存在</h1><a className="text-link" href="#/">返回概览</a>
  </section> }
}
