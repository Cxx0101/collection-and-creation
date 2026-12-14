import { useCallback, useEffect, useState } from 'react'
import { api, del, patch, post, put } from '../api'
import { useAdmin } from '../AppContext'
import { Confirm, Empty, Modal } from '../components'
import { Select } from '../Select'
import type { AdminUser } from '../types'

type SettingsPayload = { settings: Record<string, string> }

const EMPTY_USER = {
  phone: '',
  password: '',
  nickname: '',
  role: 'user',
  status: 'active',
  credits: 0,
}

export default function UsersPage() {
  const { toast } = useAdmin()
  const [users, setUsers] = useState<AdminUser[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [loading, setLoading] = useState(false)
  const [search, setSearch] = useState('')
  const [debouncedSearch, setDebouncedSearch] = useState('')
  const [policy, setPolicy] = useState({
    enabled: true,
    smsRequired: false,
    giftCredits: 0,
    contactAdmin: '',
    smsSignName: '',
    smsTemplateCode: '',
  })
  const [userOpen, setUserOpen] = useState(false)
  const [userEdit, setUserEdit] = useState<AdminUser | null>(null)
  const [userForm, setUserForm] = useState(EMPTY_USER)
  const [creditTarget, setCreditTarget] = useState<AdminUser | null>(null)
  const [creditForm, setCreditForm] = useState<{ direction: 'add' | 'sub'; amount: string; note: string }>({
    direction: 'add',
    amount: '',
    note: '',
  })
  const [resetTarget, setResetTarget] = useState<AdminUser | null>(null)
  const [resetPassword, setResetPassword] = useState('')
  const [tempPassword, setTempPassword] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<AdminUser | null>(null)
  const [statusTarget, setStatusTarget] = useState<AdminUser | null>(null)
  const [busy, setBusy] = useState(false)

  const loadUsers = useCallback(async (signal?: AbortSignal) => {
    setLoading(true)
    try {
      const query = new URLSearchParams({ page: String(page), pageSize: String(pageSize) })
      const keyword = debouncedSearch.trim()
      if (keyword) query.set('q', keyword)
      const data = await api<{ list: AdminUser[]; total: number; page: number; pageSize: number }>(
        `/admin/users?${query.toString()}`,
        signal ? { signal } : undefined,
      )
      setUsers(data.list)
      setTotal(data.total)
    } catch (error) {
      if (signal?.aborted) return
      toast(error instanceof Error ? error.message : '用户列表加载失败', 'error')
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [debouncedSearch, page, pageSize, toast])

  const loadSettings = useCallback(async () => {
    try {
      const data = await api<SettingsPayload>('/admin/settings')
      setPolicy({
        enabled: data.settings['registration.enabled'] === 'true',
        smsRequired: data.settings['registration.smsRequired'] === 'true',
        giftCredits: Number(data.settings['registration.giftCredits'] || 0),
        contactAdmin:
          data.settings['registration.contactAdmin'] ||
          '当前已关闭短信验证码，忘记密码请联系管理员在后台重置。',
        smsSignName: data.settings['sms.signName'] || '',
        smsTemplateCode: data.settings['sms.templateCode'] || '',
      })
    } catch (error) {
      toast(error instanceof Error ? error.message : '注册策略加载失败', 'error')
    }
  }, [toast])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedSearch(search)
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [search])

  useEffect(() => {
    const controller = new AbortController()
    void loadUsers(controller.signal)
    return () => controller.abort()
  }, [loadUsers])

  useEffect(() => {
    void loadSettings()
  }, [loadSettings])

  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const savePolicy = async () => {
    setBusy(true)
    try {
      const next = {
        'registration.enabled': String(policy.enabled),
        'registration.smsRequired': String(policy.smsRequired),
        'registration.giftCredits': String(policy.giftCredits),
        'registration.contactAdmin': policy.contactAdmin,
        'sms.signName': policy.smsSignName,
        'sms.templateCode': policy.smsTemplateCode,
      }
      await put('/admin/settings', { settings: next })
      toast('注册策略与短信网关参数已保存并即时生效', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '策略保存失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const openUser = (user?: AdminUser) => {
    setUserEdit(user || null)
    setUserForm(
      user
        ? { phone: user.phone, password: '', nickname: user.nickname, role: user.role, status: user.status, credits: 0 }
        : EMPTY_USER,
    )
    setUserOpen(true)
  }

  const saveUser = async () => {
    setBusy(true)
    try {
      if (userEdit) {
        const row = await patch<AdminUser>(`/admin/users/${userEdit.id}`, {
          nickname: userForm.nickname,
          role: userForm.role,
        })
        setUsers((current) => current.map((user) => (user.id === row.id ? row : user)))
        toast('用户资料已更新', 'success')
      } else {
        await post<AdminUser>('/admin/users', userForm)
        if (page === 1) await loadUsers()
        else setPage(1)
        toast('管理员已创建新用户', 'success')
      }
      setUserOpen(false)
    } catch (error) {
      toast(error instanceof Error ? error.message : '用户保存失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const adjustCredits = async () => {
    const amount = Math.floor(Number(creditForm.amount) || 0)
    if (!creditTarget || amount <= 0) return toast('请输入大于 0 的积分变动数量', 'error')
    const delta = creditForm.direction === 'sub' ? -amount : amount
    setBusy(true)
    try {
      const row = await post<AdminUser>(`/admin/users/${creditTarget.id}/credits`, { delta, note: creditForm.note })
      setUsers((current) => current.map((user) => (user.id === row.id ? row : user)))
      setCreditTarget(null)
      setCreditForm({ direction: 'add', amount: '', note: '' })
      toast('用户积分已调整并记录账本', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '积分调整失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const resetUserPassword = async () => {
    if (!resetTarget) return
    setBusy(true)
    try {
      const data = await post<{ temporaryPassword: string }>(`/admin/users/${resetTarget.id}/reset-password`, {
        newPassword: resetPassword.trim(),
      })
      setTempPassword(data.temporaryPassword)
      await loadUsers()
      toast('密码已重置，旧设备登录态立即失效', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '密码重置失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const toggleUserStatus = async (target: AdminUser) => {
    if (busy) return
    const nextStatus = target.status === 'active' ? 'disabled' : 'active'
    setBusy(true)
    try {
      const row = await patch<AdminUser>(`/admin/users/${target.id}`, {
        nickname: target.nickname,
        role: target.role,
        status: nextStatus,
      })
      setUsers((current) => current.map((user) => (user.id === row.id ? row : user)))
      setStatusTarget(null)
      toast(nextStatus === 'active' ? '用户已启用，会话版本已刷新' : '用户已禁用，旧端已强制下线')
    } catch (error) {
      toast(error instanceof Error ? error.message : '用户状态切换失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const removeUser = async () => {
    if (!deleteTarget || busy) return
    setBusy(true)
    try {
      await del(`/admin/users/${deleteTarget.id}`)
      setDeleteTarget(null)
      if (users.length <= 1 && page > 1) {
        setPage((current) => current - 1)
      } else {
        await loadUsers()
      }
      toast('用户已删除，历史财务记录保留')
    } catch (error) {
      toast(error instanceof Error ? error.message : '删除用户失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="view-section active">
      <div className="page-head">
        <div>
          <h1 className="page-title">用户管理与注册安全策略</h1>
          <p className="page-sub">
            控制自主注册开关、短信验证码网关、新人赠分，以及关闭短信后管理员后台重置密码（立即递增 token_version）。
          </p>
        </div>
        <button type="button" className="btn btn-accent" onClick={() => openUser()}>
          + 新增用户
        </button>
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}>
          <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>注册与短信验证码策略</h2>
          <button type="button" className="btn btn-primary btn-sm" onClick={() => void savePolicy()} disabled={busy}>
            保存策略配置
          </button>
        </div>
        <div className="grid-3">
          <div className="switch-row">
            <div>
              <strong>开放用户自主注册</strong>
              <div className="help-text">手机号注册，无需审核即刻激活</div>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={policy.enabled}
              className={`toggle-pill ${policy.enabled ? 'on' : ''}`}
              onClick={() => setPolicy((current) => ({ ...current, enabled: !current.enabled }))}
              aria-label="切换开放注册"
            />
          </div>
          <div className="switch-row">
            <div>
              <strong>开启短信验证码校验</strong>
              <div className="help-text">关闭后隐藏验证码，由管理员重置</div>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={policy.smsRequired}
              className={`toggle-pill ${policy.smsRequired ? 'on' : ''}`}
              onClick={() => setPolicy((current) => ({ ...current, smsRequired: !current.smsRequired }))}
              aria-label="切换短信验证码"
            />
          </div>
          <div className="switch-row">
            <div>
              <strong>新用户注册赠送积分</strong>
              <div className="help-text">注册完成即自动写入共享积分池</div>
            </div>
            <input
              className="input tabular"
              style={{ width: 96, height: 36, textAlign: 'right', fontWeight: 600 }}
              type="number"
              min={0}
              value={policy.giftCredits}
              onChange={(event) => setPolicy((current) => ({ ...current, giftCredits: Number(event.target.value) }))}
              aria-label="新用户注册赠送积分"
            />
          </div>
        </div>
        <div className="grid-2">
          <div className="field">
            <span className="field-label">关闭短信时「忘记密码」联系管理员指引文案</span>
            <input
              className="input"
              value={policy.contactAdmin}
              onChange={(event) => setPolicy((current) => ({ ...current, contactAdmin: event.target.value }))}
            />
          </div>
          <div className="field">
            <span className="field-label">短信网关参数（仅开启短信时生效）</span>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
              <input
                className="input"
                placeholder="签名：星芒创作"
                value={policy.smsSignName}
                onChange={(event) => setPolicy((current) => ({ ...current, smsSignName: event.target.value }))}
              />
              <input
                className="input"
                placeholder="模板 ID：SMS_465201"
                value={policy.smsTemplateCode}
                onChange={(event) => setPolicy((current) => ({ ...current, smsTemplateCode: event.target.value }))}
              />
            </div>
          </div>
        </div>
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
          <input
            className="input"
            style={{ maxWidth: 300 }}
            placeholder="搜索手机号或昵称..."
            aria-label="搜索手机号或昵称"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <span className="help-text">
            提示：管理员重置密码或禁用账号会立即使该账号在所有旧设备上的登录态失效。
          </span>
        </div>

        {users.length ? (
          <>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>手机号</th>
                    <th>昵称</th>
                    <th>角色</th>
                    <th>可用积分</th>
                    <th>会话版本</th>
                    <th>状态</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {users.map((user) => (
                    <tr key={user.id}>
                      <td className="tabular"><strong>{user.phone}</strong></td>
                      <td>{user.nickname}</td>
                      <td><span className={`badge ${user.role === 'admin' ? 'badge-dark' : ''}`}>{user.role}</span></td>
                      <td className="tabular"><strong>{user.credits.toLocaleString()}</strong></td>
                      <td className="tabular"><code>v{user.tokenVersion || 1}</code></td>
                      <td>
                        <span className={`badge ${user.status === 'active' ? 'badge-success' : 'badge-danger'}`}>
                          {user.status === 'active' ? '正常' : '已禁用'}
                        </span>
                      </td>
                      <td>
                        <div className="user-row-actions">
                          <button type="button" className="btn btn-outline btn-sm" onClick={() => openUser(user)}>编辑</button>
                          <button
                            type="button"
                            className="btn btn-outline btn-sm"
                            onClick={() => {
                              setCreditTarget(user)
                              setCreditForm({ direction: 'add', amount: '', note: '' })
                            }}
                          >
                            调账
                          </button>
                          <button
                            type="button"
                            className="btn btn-outline btn-sm"
                            onClick={() => {
                              setResetTarget(user)
                              setResetPassword('')
                              setTempPassword('')
                            }}
                          >
                            重置密码
                          </button>
                          <button
                            type="button"
                            className="btn btn-outline btn-sm"
                            onClick={() => {
                              if (user.status === 'active') setStatusTarget(user)
                              else void toggleUserStatus(user)
                            }}
                            disabled={busy}
                          >
                            {user.status === 'active' ? '禁用' : '启用'}
                          </button>
                          {user.role !== 'admin' ? (
                            <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setDeleteTarget(user)}>
                              删除
                            </button>
                          ) : null}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
              <span className="help-text tabular">
                共 {total.toLocaleString()} 位用户 · 第 {page} / {totalPages} 页{loading ? '（加载中…）' : ''}
              </span>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <Select
                  className="select"
                  style={{ width: 112, height: 32 }}
                  value={String(pageSize)}
                  onChange={(event) => {
                    setPageSize(Number(event.target.value))
                    setPage(1)
                  }}
                  aria-label="每页显示条数"
                >
                  <option value="20">20 条/页</option>
                  <option value="50">50 条/页</option>
                  <option value="100">100 条/页</option>
                </Select>
                <button
                  type="button"
                  className="btn btn-outline btn-sm"
                  disabled={loading || page <= 1}
                  onClick={() => setPage((current) => Math.max(1, current - 1))}
                >
                  上一页
                </button>
                <button
                  type="button"
                  className="btn btn-outline btn-sm"
                  disabled={loading || page >= totalPages}
                  onClick={() => setPage((current) => Math.min(totalPages, current + 1))}
                >
                  下一页
                </button>
              </div>
            </div>
          </>
        ) : (
          <Empty>{loading ? '正在加载用户列表…' : '没有匹配的用户。'}</Empty>
        )}
      </div>

      <Modal
        open={userOpen}
        title={userEdit ? '编辑用户资料' : '后台新增用户'}
        onClose={() => setUserOpen(false)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setUserOpen(false)}>取消</button>
            <button type="button" className="btn btn-accent" onClick={() => void saveUser()} disabled={busy}>
              {busy ? '保存中…' : '保存用户'}
            </button>
          </>
        }
      >
        <div className="grid-2">
          <div className="field">
            <span className="field-label">手机号</span>
            <input
              className="input tabular"
              value={userForm.phone}
              onChange={(event) => setUserForm((current) => ({ ...current, phone: event.target.value }))}
              disabled={Boolean(userEdit)}
              maxLength={11}
            />
          </div>
          <div className="field">
            <span className="field-label">昵称</span>
            <input
              className="input"
              value={userForm.nickname}
              onChange={(event) => setUserForm((current) => ({ ...current, nickname: event.target.value }))}
            />
          </div>
        </div>
        <div className="grid-2">
          <div className="field">
            <span className="field-label">角色</span>
            <Select
              className="select"
              value={userForm.role}
              onChange={(event) => setUserForm((current) => ({ ...current, role: event.target.value }))}
            >
              <option value="user">普通用户 (user)</option>
              <option value="admin">管理员 (admin)</option>
            </Select>
          </div>
          {!userEdit ? (
            <div className="field">
              <span className="field-label">初始积分</span>
              <input
                className="input tabular"
                type="number"
                min={0}
                value={userForm.credits}
                onChange={(event) => setUserForm((current) => ({ ...current, credits: Number(event.target.value) }))}
              />
            </div>
          ) : (
            <div className="field">
              <span className="field-label">当前状态</span>
              <input className="input" value={userEdit.status === 'active' ? '正常' : '已禁用'} disabled />
            </div>
          )}
        </div>
        {!userEdit ? (
          <div className="field">
            <span className="field-label">初始密码（至少 8 位）</span>
            <input
              className="input"
              type="password"
              value={userForm.password}
              onChange={(event) => setUserForm((current) => ({ ...current, password: event.target.value }))}
            />
          </div>
        ) : null}
      </Modal>

      <Modal
        open={Boolean(creditTarget)}
        title={`人工积分调账 · ${creditTarget?.nickname || ''}`}
        busy={busy}
        closeDisabled={busy}
        onClose={() => setCreditTarget(null)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setCreditTarget(null)} disabled={busy}>取消</button>
            <button type="button" className="btn btn-accent" onClick={() => void adjustCredits()} disabled={busy}>确认调账</button>
          </>
        }
      >
        <div className="help-text">
          当前余额：<strong className="tabular">{creditTarget?.credits || 0}</strong> 积分（调账将写入不可篡改的后台人工调账流水）
        </div>
        <div className="grid-2">
          <div className="field">
            <span className="field-label">调账方向</span>
            <Select
              className="select"
              aria-label="调账方向"
              value={creditForm.direction}
              onChange={(event) =>
                setCreditForm((current) => ({
                  ...current,
                  direction: event.target.value === 'sub' ? 'sub' : 'add',
                }))
              }
            >
              <option value="add">增加积分 (+)</option>
              <option value="sub">扣减积分 (-)</option>
            </Select>
          </div>
          <label className="field">
            <span className="field-label">变动积分数量</span>
            <input
              className="input tabular"
              type="number"
              min={1}
              value={creditForm.amount}
              placeholder="输入正整数，例如 200"
              onChange={(event) => {
                const cleaned = event.target.value.replace(/[^\d]/g, '')
                setCreditForm((current) => ({ ...current, amount: cleaned }))
              }}
            />
          </label>
        </div>
        <label className="field">
          <span className="field-label">操作备注</span>
          <input
            className="input"
            value={creditForm.note}
            onChange={(event) => setCreditForm((current) => ({ ...current, note: event.target.value }))}
            placeholder="如：客服补偿 / 异常退费"
          />
        </label>
      </Modal>

      <Modal
        open={Boolean(resetTarget)}
        title={`重置密码 · ${resetTarget?.phone || ''}`}
        busy={busy}
        closeDisabled={busy}
        onClose={() => {
          setResetTarget(null)
          setTempPassword('')
        }}
        footer={
          tempPassword ? (
            <>
              <button
                type="button"
                className="btn btn-outline"
                onClick={() => {
                  void navigator.clipboard?.writeText(tempPassword)
                  toast('临时密码已复制到剪贴板', 'success')
                }}
              >
                复制临时密码
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => {
                  setResetTarget(null)
                  setTempPassword('')
                }}
              >
                完成
              </button>
            </>
          ) : (
            <>
              <button type="button" className="btn btn-outline" onClick={() => setResetTarget(null)} disabled={busy}>取消</button>
              <button type="button" className="btn btn-accent" onClick={() => void resetUserPassword()} disabled={busy}>
                确认重置并踢出旧会话
              </button>
            </>
          )
        }
      >
        {tempPassword ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div className="badge badge-success" style={{ alignSelf: 'flex-start' }}>重置成功</div>
            <div>请将以下临时密码安全地交给用户，页面关闭后不再展示：</div>
            <div className="card tabular" style={{ padding: 14, fontSize: 20, fontWeight: 600, textAlign: 'center', letterSpacing: '0.04em' }}>
              {tempPassword}
            </div>
            <div className="help-text">旧设备的登录状态已经失效，用户需使用新密码重新登录。</div>
          </div>
        ) : (
          <>
            <div style={{ background: 'var(--warning-bg)', border: '1px solid var(--warning-border)', borderRadius: 10, padding: '10px 12px', fontSize: 12.5, color: 'var(--warning)' }}>
              安全联动：重置密码后系统将立即把该用户的 <code>token_version</code> 从 v{resetTarget?.tokenVersion || 1} 递增至 v{(resetTarget?.tokenVersion || 1) + 1}，旧 JWT 随之下线。
            </div>
            <div className="field">
              <span className="field-label">设置新登录密码（留空自动生成 10 位随机密码）</span>
              <input
                className="input"
                type="text"
                value={resetPassword}
                onChange={(event) => setResetPassword(event.target.value)}
                placeholder="至少 8 位，留空自动生成"
              />
            </div>
          </>
        )}
      </Modal>

      <Confirm
        open={Boolean(statusTarget)}
        title="确认禁用该账号"
        description={`禁用用户 ${statusTarget?.phone || ''}（${statusTarget?.nickname || ''}）后，其所有设备上的登录会话将立即失效且无法继续登录。`}
        confirmText="确认禁用"
        danger
        onCancel={() => setStatusTarget(null)}
        onConfirm={() => statusTarget && void toggleUserStatus(statusTarget)}
      />

      <Confirm
        open={Boolean(deleteTarget)}
        title="确认删除用户"
        description={`将永久删除「${deleteTarget?.nickname || ''}」（${deleteTarget?.phone || ''}）及私有素材和配置。存在积分、支付记录或运行中任务时将拒绝删除，可改为禁用账号。`}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void removeUser()}
      />
    </section>
  )
}
