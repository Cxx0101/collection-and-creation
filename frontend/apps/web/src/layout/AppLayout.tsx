import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { api, del } from '../api'
import { useApp } from '../AppContext'
import { ConfirmModal } from '../components'
import { BrandIdentity, UserAvatar } from '../Brand'
import type { StudioJob } from '../types'
import { PulseIcon, SearchIcon, WalletIcon } from '../icons'
import { navClass, WorkspaceNav } from './WorkspaceNav'

function statusLabel(status: string) {
  return (
    {
      running: '运行中',
      queued: '排队中',
      waiting_for_user: '待确认',
      succeeded: '已成功',
      failed: '已失败',
      cancelled: '已取消',
    }[status] || status
  )
}

function canDeleteJob(status: string) {
  return ['succeeded', 'failed', 'cancelled'].includes(status)
}

export default function AppLayout({ children }: { children?: ReactNode }) {
  const { user, logout, refreshUser, toast } = useApp()
  const navigate = useNavigate()
  const location = useLocation()
  const [search, setSearch] = useState('')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [jobs, setJobs] = useState<StudioJob[]>([])
  const [deleteJob, setDeleteJob] = useState<StudioJob | null>(null)
  const [deletingJob, setDeletingJob] = useState(false)
  const drawerPanelRef = useRef<HTMLDivElement>(null)
  const completedRef = useRef<Set<number> | null>(null)

  const loadJobs = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await api<StudioJob[]>('/studio/jobs', signal ? { signal } : undefined)
      if (signal?.aborted) return
      setJobs(next)
      if (completedRef.current === null) {
        completedRef.current = new Set(
          next.filter((job) => ['succeeded', 'failed', 'cancelled'].includes(job.status)).map((job) => job.id),
        )
        return
      }
      const newlyCompleted = next.some(
        (job) => ['succeeded', 'failed', 'cancelled'].includes(job.status) && !completedRef.current!.has(job.id),
      )
      next.forEach((job) => {
        if (['succeeded', 'failed', 'cancelled'].includes(job.status)) completedRef.current!.add(job.id)
      })
      if (newlyCompleted) void refreshUser()
    } catch {
      // Transient polling failures should not replace the last visible task state.
    }
  }, [refreshUser])

  const activeJobs = useMemo(
    () => jobs.filter((job) => ['running', 'queued', 'waiting_for_user'].includes(job.status)).length,
    [jobs],
  )

  useEffect(() => {
    const controller = new AbortController()
    void loadJobs(controller.signal)
    return () => controller.abort()
  }, [loadJobs])

  useEffect(() => {
    if (!drawerOpen && activeJobs === 0) return
    let timer: number | null = null
    let controller: AbortController | null = null
    const schedule = () => {
      timer = window.setTimeout(() => {
        if (document.visibilityState === 'visible') {
          controller?.abort()
          controller = new AbortController()
          void loadJobs(controller.signal).finally(() => {
            if (timer !== null) schedule()
          })
        } else {
          schedule()
        }
      }, 10_000)
    }
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        controller?.abort()
        controller = new AbortController()
        void loadJobs(controller.signal)
      }
    }
    schedule()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      if (timer !== null) window.clearTimeout(timer)
      timer = null
      controller?.abort()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [activeJobs, drawerOpen, loadJobs])

  useEffect(() => {
    if (drawerOpen) void loadJobs()
  }, [drawerOpen, loadJobs])

  useEffect(() => {
    if (location.state?.openTaskDrawer === true) setDrawerOpen(true)
  }, [location.key, location.state])

  useEffect(() => {
    if (!drawerOpen) return
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    drawerPanelRef.current?.focus()
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !deleteJob) setDrawerOpen(false)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => {
      document.body.style.overflow = prevOverflow
      window.removeEventListener('keydown', onKeyDown)
      if (previous?.isConnected) previous.focus()
    }
  }, [drawerOpen, deleteJob])

  const openTasks = useCallback(() => setDrawerOpen(true), [])
  const outletContext = useMemo(() => ({ openTasks }), [openTasks])
  const submitSearch = () => {
    if (!search.trim()) return
    if (/^https?:\/\//i.test(search.trim())) {
      navigate('/clone', { state: { sourceUrl: search.trim() } })
    } else {
      navigate('/studio', { state: { prompt: search.trim() } })
    }
  }

  const removeJob = async () => {
    if (!deleteJob || deletingJob) return
    const target = deleteJob
    setDeletingJob(true)
    try {
      await del<{ deleted: boolean }>(`/studio/jobs/${target.id}`)
      setJobs((current) => current.filter((job) => job.id !== target.id))
      completedRef.current?.delete(target.id)
      setDeleteJob(null)
      toast(`任务 #${target.id} 已删除，产物仍保留在个人资产库`, 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '任务删除失败', 'error')
    } finally {
      setDeletingJob(false)
    }
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <button type="button" className="brand" onClick={() => navigate('/')} aria-label="返回灵感广场">
          <BrandIdentity />
        </button>

        <div className="sidebar-search">
          <SearchIcon size={15} />
          <input
            type="search"
            placeholder="搜索作品或粘贴链接"
            aria-label="搜索作品或粘贴链接"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            onKeyDown={(event) => event.key === 'Enter' && submitSearch()}
          />
        </div>

        <WorkspaceNav />

        <div className="rail-group">
          <span className="rail-group-label">工作台</span>
          <button type="button" className="rail-item rail-action" onClick={openTasks} aria-label="查看后台任务进度">
            <PulseIcon size={18} />
            <span className="rail-label">任务</span>
            {activeJobs > 0 ? <span className="rail-count tabular">{activeJobs}</span> : null}
          </button>
          <NavLink to="/credits" className={({ isActive }) => navClass({ isActive }, 'rail-item')} aria-label="查看并充值共用积分">
            <WalletIcon size={18} />
            <span className="rail-label">积分</span>
            <span className="rail-count tabular">{(user?.credits ?? 0).toLocaleString()}</span>
          </NavLink>
        </div>

        <div className="rail-spacer" />

        <button type="button" className="rail-user" onClick={() => navigate('/profile')} aria-label="个人中心与自定义模型绑定">
          <UserAvatar src={user?.avatarUrl} name={user?.nickname} />
          <span className="rail-user-text">
            <span className="rail-user-name">{user?.nickname || '创作者'}</span>
            {/* <span className="rail-user-sub">个人中心与模型绑定</span> */}
          </span>
        </button>
      </aside>

      <header className="mobile-top">
        <button type="button" className="brand" onClick={() => navigate('/')} aria-label="返回灵感广场">
          <BrandIdentity />
        </button>
        <div className="mobile-top-actions">
          <NavLink to="/credits" className="pill-btn" aria-label="查看并充值共用积分">
            <WalletIcon size={16} />
            <span>积分</span>
          </NavLink>
          <button type="button" className="pill-btn" onClick={openTasks} aria-label="查看后台任务进度">
            <PulseIcon size={16} />
            <span className="badge tabular">{activeJobs}</span>
          </button>
          <button type="button" className="user-chip" onClick={() => navigate('/profile')} aria-label="个人中心与自定义模型绑定">
            <UserAvatar src={user?.avatarUrl} name={user?.nickname} />
          </button>
        </div>
      </header>

      <WorkspaceNav mobile />

      <main className="main-wrap">
        <div className="container">{children ?? <Outlet context={outletContext} />}</div>
      </main>

      {drawerOpen ? (
        <div className="drawer-backdrop open" onClick={(event) => event.target === event.currentTarget && setDrawerOpen(false)} role="presentation">
          <div ref={drawerPanelRef} tabIndex={-1} className="drawer-panel" role="dialog" aria-modal="true" aria-label="异步任务与积分冻结状态">
            <div className="modal-head">
              <h3>异步任务与积分冻结状态</h3>
              <button type="button" className="btn btn-outline btn-sm" onClick={() => setDrawerOpen(false)} aria-label="关闭异步任务面板">
                关闭
              </button>
            </div>
            <div className="modal-body" style={{ flex: 1 }}>
              {jobs.length ? (
                jobs.map((job) => (
                  <div key={job.id} className="card" style={{ padding: '12px 14px', display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                      <strong style={{ fontSize: 13.5 }}>{job.toolName}</strong>
                      <span className={`badge ${job.status === 'succeeded' ? 'badge-success' : job.status === 'failed' ? 'badge-danger' : 'badge-warning'}`}>
                        {statusLabel(job.status)}
                      </span>
                    </div>
                    <div className="help-text">模型：{job.modelLabel || job.modelId || '平台默认'} · 消耗 {job.creditsCharged} 积分</div>
                    <div className="help-text tabular">任务 #{job.id} · {new Date(job.createdAt).toLocaleString()}</div>
                    {job.status === 'failed' && job.errorMessage ? (
                      <div className="help-text" style={{ color: 'var(--danger)' }}>失败原因：{job.errorMessage}</div>
                    ) : null}
                    {job.status === 'cancelled' ? (
                      <div className="help-text">任务已取消，冻结积分已原路退回。</div>
                    ) : null}
                    {job.tool === 'clone_analyze' || canDeleteJob(job.status) ? (
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 2 }}>
                        {job.tool === 'clone_analyze' ? (
                          <button
                            type="button"
                            className="text-button"
                            style={{ padding: 0 }}
                            onClick={() => {
                              setDrawerOpen(false)
                              navigate('/clone', { state: { analyzeJobId: job.id } })
                            }}
                          >
                            {job.status === 'succeeded'
                              ? '进入解析页 →'
                              : job.status === 'failed' || job.status === 'cancelled'
                                ? '返回解析页重试 →'
                                : '查看解析进度 →'}
                          </button>
                        ) : null}
                        {job.tool !== 'clone_analyze' && job.status === 'succeeded' && job.resultCount > 0 ? (
                          <button
                            type="button"
                            className="text-button"
                            style={{ padding: 0 }}
                            onClick={() => {
                              setDrawerOpen(false)
                              navigate('/library', { state: { tab: 'assets' } })
                            }}
                          >
                            查看 {job.resultCount} 个产物 →
                          </button>
                        ) : null}
                        {canDeleteJob(job.status) ? (
                          <button
                            type="button"
                            className="btn btn-danger-outline btn-sm"
                            style={{ marginLeft: 'auto' }}
                            onClick={() => setDeleteJob(job)}
                          >
                            删除
                          </button>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                ))
              ) : (
                <div className="help-text" style={{ textAlign: 'center', padding: '40px 10px' }}>
                  暂无异步任务
                </div>
              )}
              <button type="button" className="btn btn-outline btn-sm" onClick={() => {
                setDrawerOpen(false)
                navigate('/library', { state: { tab: 'assets' } })
              }} style={{ marginTop: 8 }}>
                前往个人资产库查看产物
              </button>
              <button
                type="button"
                className="btn btn-outline btn-sm"
                onClick={() => {
                  setDrawerOpen(false)
                  logout()
                  navigate('/login')
                }}
              >
                退出登录
              </button>
            </div>
          </div>
        </div>
      ) : null}

      <ConfirmModal
        open={Boolean(deleteJob)}
        title="确认删除"
        description={
          deleteJob
            ? `将删除任务 #${deleteJob.id}「${deleteJob.toolName}」的记录，已生成的产物仍保留在个人资产库。此操作不可恢复。`
            : ''
        }
        confirmText={deletingJob ? '删除中…' : '确认删除'}
        danger
        onCancel={() => {
          if (!deletingJob) setDeleteJob(null)
        }}
        onConfirm={() => void removeJob()}
      />
    </div>
  )
}
