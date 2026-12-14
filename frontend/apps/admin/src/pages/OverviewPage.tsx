import { useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import type { AdminStats, StorageConfig, TrendPoint } from '../types'

function money(cents: number) {
  return `¥${(cents / 100).toLocaleString(undefined, { minimumFractionDigits: 0, maximumFractionDigits: 2 })}`
}

export default function OverviewPage() {
  const [stats, setStats] = useState<AdminStats | null>(null)
  const [trend, setTrend] = useState<TrendPoint[]>([])
  const [storage, setStorage] = useState<StorageConfig[]>([])
  const [showTable, setShowTable] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [loadAttempt, setLoadAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    const options = { signal: controller.signal }
    void Promise.all([
      api<AdminStats>('/admin/stats', options),
      api<TrendPoint[]>('/admin/trend', options),
      api<StorageConfig[]>('/admin/storage', options),
    ]).then(([nextStats, nextTrend, nextStorage]) => {
      if (controller.signal.aborted) return
      setStats(nextStats)
      setTrend(nextTrend)
      setStorage(nextStorage)
    }).catch((error) => {
      if (!controller.signal.aborted) {
        setLoadError(error instanceof Error ? error.message : '概览数据加载失败')
      }
    })
    return () => controller.abort()
  }, [loadAttempt])

  const activeStorage = storage.find((item) => item.enabled)
  const paymentChannels = stats?.payments?.fyepayEnabled
    ? 2
    : [stats?.payments?.alipayDirectEnabled, stats?.payments?.wechatDirectEnabled].filter(Boolean).length
  const maxConsumed = useMemo(() => Math.max(1, ...trend.map((point) => point.consumedCredits)), [trend])
  const maxRecharge = useMemo(() => Math.max(1, ...trend.map((point) => point.rechargeCents / 100)), [trend])

  const pageHead = (
    <div className="page-head">
      <div>
        <h1 className="page-title">全站运营概览与系统健康</h1>
        <p className="page-sub">非 SaaS 统一治理视图：监控支付宝/微信充值营收、积分消费消耗与 Go Worker 异步任务运行态。</p>
      </div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <span className={`badge ${stats ? 'badge-success' : loadError ? 'badge-danger' : 'badge-warning'}`}>
          {stats ? 'API 与数据库已响应' : loadError ? '概览暂不可用' : '正在检查服务状态'}
        </span>
        <button
          type="button"
          className="btn btn-outline btn-sm"
          onClick={() => {
            setLoadError('')
            setLoadAttempt((current) => current + 1)
          }}
        >
          刷新数据
        </button>
      </div>
    </div>
  )

  if (!stats) {
    return (
      <section className="view-section active">
        {pageHead}
        <div className="aligned-card">
          <div className="card-body-flex">
            {loadError ? (
              <>
                <p className="help-text" role="alert">{loadError}</p>
                <div>
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => {
                    setLoadError('')
                    setLoadAttempt((attempt) => attempt + 1)
                  }}>
                    重新加载
                  </button>
                </div>
              </>
            ) : <p className="help-text" role="status">正在加载运营统计…</p>}
          </div>
        </div>
      </section>
    )
  }

  return (
    <section className="view-section active">
      {pageHead}

      <div className="grid-4">
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span className="help-text">累计已核销充值实收</span>
              <span className="badge badge-accent">{stats?.revenueChangePercent == null ? '暂无昨日对比' : `${stats.revenueChangePercent >= 0 ? '+' : ''}${stats.revenueChangePercent.toFixed(1)}% 较昨日`}</span>
            </div>
            <div className="tabular" style={{ fontSize: 30, fontWeight: 600, letterSpacing: '-0.01em', fontFamily: 'var(--font-mono)' }}>{money(stats?.revenueCents || 0)}</div>
            <div className="help-text">支付宝 / 微信在线直充通道</div>
          </div>
        </div>
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span className="help-text">今日全站积分消耗</span>
              <span className="badge badge-accent">共用积分池</span>
            </div>
            <div className="tabular" style={{ fontSize: 30, fontWeight: 600, letterSpacing: '-0.01em', fontFamily: 'var(--font-mono)' }}>{(stats?.todayConsumed || 0).toLocaleString()}</div>
            <div className="help-text">采集 {stats?.collectionPagesToday || 0} 页 · 创作与复刻按任务流水结算</div>
          </div>
        </div>
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span className="help-text">全站注册用户总数</span>
              <span className="badge">活跃 {stats?.activeUsers || 0}</span>
            </div>
            <div className="tabular" style={{ fontSize: 30, fontWeight: 600, letterSpacing: '-0.01em', fontFamily: 'var(--font-mono)' }}>{(stats?.totalUsers || 0).toLocaleString()}</div>
            <div className="help-text">今日新增 {stats?.todayNewUsers || 0} · {stats?.registrationEnabled ? '公开注册已开启' : '公开注册已关闭'}</div>
          </div>
        </div>
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span className="help-text">运行中 / 待确认任务</span>
              <span className="badge badge-dark">{stats ? `运行 ${stats.workers.running} · 排队 ${stats.workers.queued}` : '读取队列中'}</span>
            </div>
            <div className="tabular" style={{ fontSize: 30, fontWeight: 600, letterSpacing: '-0.01em', fontFamily: 'var(--font-mono)' }}>{stats?.activeJobs || 0}</div>
            <div className="help-text">含采集、创作及自动化 · 取消仅退回站内冻结积分</div>
          </div>
        </div>
      </div>

      <div className="grid-2">
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>近 7 日充值与积分消耗趋势</h2>
              <button type="button" className="btn btn-outline btn-sm" onClick={() => setShowTable((current) => !current)}>
                {showTable ? '切换图表' : '切换数据明细表'}
              </button>
            </div>
            {showTable ? (
              <div className="table-wrap" style={{ marginTop: 8 }}>
                <table>
                  <thead>
                    <tr>
                      <th>日期</th>
                      <th>充值实收</th>
                      <th>积分消耗</th>
                    </tr>
                  </thead>
                  <tbody>
                    {trend.map((point) => (
                      <tr key={point.date}>
                        <td>{point.date}</td>
                        <td className="tabular">{money(point.rechargeCents)}</td>
                        <td className="tabular">{point.consumedCredits.toLocaleString()}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <div style={{ marginTop: 12 }}>
                <div style={{ height: 256, display: 'flex', alignItems: 'flex-end', gap: 14, padding: '14px 12px 0', borderBottom: '1px solid var(--border)' }}>
                  {trend.map((point) => {
                    const consumedHeight = point.consumedCredits > 0 ? Math.max(8, (point.consumedCredits / maxConsumed) * 185) : 4
                    const rechargeHeight = point.rechargeCents > 0 ? Math.max(8, ((point.rechargeCents / 100) / maxRecharge) * 185) : 4
                    return (
                      <div
                        key={point.date}
                        style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 5, minWidth: 0 }}
                        aria-label={`${point.date} 积分消耗 ${point.consumedCredits}，充值 ${money(point.rechargeCents)}`}
                      >
                        <div style={{ display: 'flex', alignItems: 'flex-end', gap: 5, height: 208, width: '100%', justifyContent: 'center' }}>
                          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 3, width: '40%' }}>
                            <span className="help-text tabular" style={{ fontSize: 10.5, lineHeight: 1 }}>
                              {point.consumedCredits > 0 ? point.consumedCredits.toLocaleString() : ''}
                            </span>
                            <div
                              title={`积分消耗 ${point.consumedCredits}`}
                              style={{ width: '100%', minWidth: 8, height: `${consumedHeight}px`, background: 'var(--primary)', borderRadius: '5px 5px 0 0' }}
                            />
                          </div>
                          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 3, width: '40%' }}>
                            <span className="help-text tabular" style={{ fontSize: 10.5, lineHeight: 1 }}>
                              {point.rechargeCents > 0 ? `¥${(point.rechargeCents / 100).toFixed(0)}` : ''}
                            </span>
                            <div
                              title={`充值 ${money(point.rechargeCents)}`}
                              style={{ width: '100%', minWidth: 8, height: `${rechargeHeight}px`, background: 'var(--accent)', borderRadius: '4px 4px 0 0' }}
                            />
                          </div>
                        </div>
                        <span className="help-text tabular">{point.label}</span>
                      </div>
                    )
                  })}
                </div>
                <div style={{ display: 'flex', justifyContent: 'center', gap: 18, marginTop: 10, flexWrap: 'wrap' }}>
                  <span className="help-text"><span style={{ display: 'inline-block', width: 8, height: 8, background: 'var(--primary)', borderRadius: 2, marginRight: 6 }} />积分消耗（独立比例）</span>
                  <span className="help-text"><span style={{ display: 'inline-block', width: 8, height: 8, background: 'var(--accent)', borderRadius: 2, marginRight: 6 }} />充值实收 ¥（独立比例）</span>
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="aligned-card">
          <div className="card-body-flex">
            <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>基础设施运行健康态</h2>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10, marginTop: 8 }}>
              <div className="switch-row">
                <div>
                  <strong>数据库引擎</strong>
                  <div className="help-text">{stats ? `MySQL ${stats.database.version}` : '正在读取数据库状态'}</div>
                </div>
                <span className="badge badge-success">{stats ? `连接池 ${stats.database.inUse}/${stats.database.maxOpen || '不限'}` : '检测中'}</span>
              </div>
              <div className="switch-row">
                <div>
                  <strong>MySQL + Go Worker 异步任务</strong>
                  <div className="help-text">{stats ? `待确认 ${stats.workers.waiting} · 启用定时计划 ${stats.workers.activeSchedules}` : '每 2 秒认领任务，创作双并发'}</div>
                </div>
                <span className="badge badge-success">{stats ? `${stats.workers.queued} 排队` : '检测中'}</span>
              </div>
              <div className="switch-row">
                <div>
                  <strong>当前激活对象存储</strong>
                  <div className="help-text">
                    {activeStorage ? `${activeStorage.provider.toUpperCase()} · ${activeStorage.bucket || '未填写 Bucket'}` : '尚未启用对象存储'}
                  </div>
                </div>
                <span className={`badge ${activeStorage ? 'badge-success' : 'badge-warning'}`}>{activeStorage ? '在线托管' : '未启用'}</span>
              </div>
              <div className="switch-row">
                <div>
                  <strong>支付网关回调状态</strong>
                  <div className="help-text">
                    {paymentChannels ? `${paymentChannels} 个在线支付通道已启用` : '尚未启用在线支付，可在系统设置中配置'}
                  </div>
                </div>
                <span className={`badge ${paymentChannels ? 'badge-success' : 'badge-warning'}`}>
                  {paymentChannels ? `已启用 ${paymentChannels}` : '待配置'}
                </span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  )
}
