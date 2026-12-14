import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Navigate, useNavigate } from 'react-router-dom'
import { api, del, patch, post, put, setToken } from '../api'
import { useApp } from '../AppContext'
import { UserAvatar } from '../Brand'
import { ConfirmModal, Modal } from '../components'
import { Select } from '../Select'
import type { RemoteModelOption, UserProvider, UserProviderModel, WechatAccount } from '../types'

const PROVIDER_PRESETS = [
  { value: 'openai', label: 'OpenAI / 兼容协议' },
  { value: 'google', label: 'Google Gemini 兼容' },
  { value: 'volcengine', label: '火山方舟' },
  { value: 'aliyun', label: '阿里云百炼' },
  { value: 'custom', label: '自定义兼容接口' },
]

const CAPABILITY_LABELS: Record<string, string> = {
  image: '图片生成',
  video: '视频生成',
  understanding: '理解 / 文案',
}

const VIDEO_MODEL_HINTS = ['seedance', 'video', 't2v', 'i2v', 'sora', 'veo', 'kling', 'hailuo', 'runway', 'pika', 'luma', 'wan2', 'wanx2']
const IMAGE_MODEL_HINTS = ['seedream', 'image', 't2i', 'imagen', 'flux', 'dall-e', 'midjourney', 'sdxl', 'stable-diffusion', 'kolors', 'recraft', 'ideogram', 'banana', 'wanx', 'qwen-image']
const TEXT_MODEL_HINTS = ['gpt', 'claude', 'gemini', 'deepseek', 'qwen', 'glm', 'doubao', 'llama', 'mistral', 'moonshot', 'kimi', 'grok', 'chat', 'vision', 'vlm', 'omni', 'text']

function inferRemoteCapability(modelId: string, declared?: string) {
  const capability = (declared || '').toLowerCase()
  if (capability.includes('video')) return { capability: 'video', label: '视频生成' }
  if (capability.includes('image')) return { capability: 'image', label: '图片生成' }
  if (['llm', 'vlm', 'chat', 'text', 'audio', 'embedding', 'understanding'].includes(capability)) {
    return { capability: 'understanding', label: '理解 / 文案' }
  }
  const normalized = modelId.toLowerCase()
  if (VIDEO_MODEL_HINTS.some((hint) => normalized.includes(hint))) return { capability: 'video', label: '视频生成' }
  if (IMAGE_MODEL_HINTS.some((hint) => normalized.includes(hint))) return { capability: 'image', label: '图片生成' }
  if (TEXT_MODEL_HINTS.some((hint) => normalized.includes(hint))) return { capability: 'understanding', label: '理解 / 文案' }
  return null
}

const EMPTY_PROVIDER = {
  provider: 'openai',
  displayName: '',
  baseUrl: 'https://api.openai.com/v1',
  apiKey: '',
  secretKey: '',
  models: '',
  capability: 'image',
  enabled: true,
}

const EMPTY_WECHAT = {
  accountName: '',
  appId: '',
  appSecret: '',
  enabled: true,
}

export default function ProfilePage() {
  const { user, config, toast, refreshUser, logout } = useApp()
  const navigate = useNavigate()
  const [nickname, setNickname] = useState(user?.nickname || '')
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [avatarFile, setAvatarFile] = useState<File | null>(null)
  const [avatarPreview, setAvatarPreview] = useState('')
  const [avatarError, setAvatarError] = useState('')
  const [uploadingAvatar, setUploadingAvatar] = useState(false)
  const avatarInputRef = useRef<HTMLInputElement>(null)
  const avatarPreviewRef = useRef('')
  const [egressIp, setEgressIp] = useState('')
  const [providers, setProviders] = useState<UserProvider[]>([])
  const [wechats, setWechats] = useState<WechatAccount[]>([])
  const [providerOpen, setProviderOpen] = useState(false)
  const [providerEdit, setProviderEdit] = useState<UserProvider | null>(null)
  const [providerForm, setProviderForm] = useState(EMPTY_PROVIDER)
  const [providerModelConfigs, setProviderModelConfigs] = useState<UserProviderModel[]>([])
  const [remoteProviderModels, setRemoteProviderModels] = useState<RemoteModelOption[]>([])
  const [remoteProviderQuery, setRemoteProviderQuery] = useState('')
  const [remoteProviderOpen, setRemoteProviderOpen] = useState(false)
  const [remoteProviderLoading, setRemoteProviderLoading] = useState(false)
  const [wechatOpen, setWechatOpen] = useState(false)
  const [wechatEdit, setWechatEdit] = useState<WechatAccount | null>(null)
  const [wechatForm, setWechatForm] = useState(EMPTY_WECHAT)
  const [busy, setBusy] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState<{ type: 'provider' | 'wechat'; id: number; label: string } | null>(null)
  const providerRequestRef = useRef<AbortController | null>(null)
  const providerSaveRef = useRef(false)

  const closeProvider = () => {
    if (busy || providerSaveRef.current) return
    providerRequestRef.current?.abort()
    providerRequestRef.current = null
    setRemoteProviderLoading(false)
    setProviderOpen(false)
  }

  useEffect(() => () => providerRequestRef.current?.abort(), [])

  const load = useCallback(async () => {
    try {
      const [providerList, wechatList] = await Promise.all([
        api<UserProvider[]>('/profile/providers'),
        api<WechatAccount[]>('/profile/wechats'),
      ])
      setProviders(providerList)
      setWechats(wechatList)
    } catch (error) {
      toast(error instanceof Error ? error.message : '个人配置加载失败', 'error')
    }
    try {
      const ip = await api<{ ip: string }>('/profile/egress-ip')
      setEgressIp(ip.ip || '')
    } catch {
      setEgressIp('')
    }
  }, [toast])

  useEffect(() => {
    setNickname(user?.nickname || '')
  }, [user?.nickname])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => () => {
    if (avatarPreviewRef.current) URL.revokeObjectURL(avatarPreviewRef.current)
  }, [])

  const invalidateProviderModels = () => {
    providerRequestRef.current?.abort()
    providerRequestRef.current = null
    setRemoteProviderLoading(false)
    setRemoteProviderModels([])
    setRemoteProviderQuery('')
    setRemoteProviderOpen(false)
  }

  if (!user) return <Navigate to="/login" replace />

  const saveAccount = async () => {
    if (!nickname.trim()) return toast('昵称不能为空', 'error')
    if (oldPassword || newPassword) {
      if (!oldPassword || !newPassword) return toast('修改密码时请同时填写当前密码与新密码', 'error')
      if (newPassword.length < 8) return toast('新密码至少 8 位', 'error')
    }
    setBusy(true)
    try {
      await patch('/me', { nickname: nickname.trim() })
      if (oldPassword && newPassword) {
        const data = await post<{ token: string }>('/me/password', { oldPassword, newPassword })
        setToken(data.token)
        setOldPassword('')
        setNewPassword('')
      }
      await refreshUser()
      toast(oldPassword && newPassword ? '账号资料与登录密码已更新' : '账号资料已保存', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '账号保存失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const copyIp = async () => {
    if (!egressIp) return toast('管理员尚未配置服务器出口 IP', 'error')
    try {
      await navigator.clipboard.writeText(egressIp)
      toast('已复制服务器出口 IP', 'success')
    } catch {
      toast('当前浏览器不允许读取剪贴板，请手动复制', 'error')
    }
  }

  const selectAvatar = (file?: File) => {
    setAvatarError('')
    if (!file) return
    if (!['image/jpeg', 'image/png'].includes(file.type)) {
      setAvatarError('请选择 JPG 或 PNG 图片')
      return
    }
    if (file.size > 5 * 1024 * 1024) {
      setAvatarError('头像不能超过 5 MB')
      return
    }
    if (avatarPreviewRef.current) URL.revokeObjectURL(avatarPreviewRef.current)
    const preview = URL.createObjectURL(file)
    avatarPreviewRef.current = preview
    setAvatarPreview(preview)
    setAvatarFile(file)
  }

  const resetAvatarSelection = () => {
    if (avatarPreviewRef.current) URL.revokeObjectURL(avatarPreviewRef.current)
    avatarPreviewRef.current = ''
    setAvatarPreview('')
    setAvatarFile(null)
    if (avatarInputRef.current) avatarInputRef.current.value = ''
  }

  const uploadAvatar = async () => {
    if (!avatarFile || uploadingAvatar) return
    setAvatarError('')
    setUploadingAvatar(true)
    try {
      const form = new FormData()
      form.append('file', avatarFile)
      await api<{ avatarUrl: string }>('/me/avatar', { method: 'POST', body: form })
      await refreshUser()
      resetAvatarSelection()
      toast('头像已更新', 'success')
    } catch (error) {
      setAvatarError(error instanceof Error ? error.message : '头像上传失败')
    } finally {
      setUploadingAvatar(false)
    }
  }

  const openProvider = (provider?: UserProvider) => {
    if (providerSaveRef.current) return
    providerRequestRef.current?.abort()
    providerRequestRef.current = null
    setProviderModelConfigs(provider?.modelConfigs?.length
      ? provider.modelConfigs.map((model) => ({ ...model }))
      : (provider?.models || '').split(',').map((model) => model.trim()).filter(Boolean)
          .map((modelId) => ({ modelId, displayName: modelId, capability: provider?.capability || 'image' })))
    setProviderEdit(provider || null)
    setProviderForm(
      provider
        ? {
            provider: provider.provider,
            displayName: provider.displayName,
            baseUrl: provider.baseUrl,
            apiKey: '',
            secretKey: '',
            models: '',
            capability: provider.modelConfigs?.[0]?.capability || provider.capability || 'image',
            enabled: provider.enabled,
          }
        : EMPTY_PROVIDER,
    )
    setRemoteProviderModels([])
    setRemoteProviderQuery('')
    setRemoteProviderOpen(false)
    setRemoteProviderLoading(false)
    setProviderOpen(true)
  }

  const visibleRemoteProviderModels = useMemo(() => {
    const terms = remoteProviderQuery.split(',').map((term) => term.trim().toLowerCase()).filter(Boolean)
    if (!terms.length) return remoteProviderModels
    return remoteProviderModels.filter((model) => terms.some((term) =>
      `${model.id} ${model.displayName || ''} ${model.ownedBy || ''}`.toLowerCase().includes(term),
    ))
  }, [remoteProviderModels, remoteProviderQuery])

  const pullProviderModels = async () => {
    if (remoteProviderLoading || busy) return
    if (!providerForm.baseUrl.trim()) return toast('请先填写 Base URL', 'error')
    if (!providerForm.apiKey.trim() && !providerEdit?.hasApiKey) {
      return toast('请先填写 API Key，或保存配置后再拉取已加密的模型列表', 'error')
    }
    providerRequestRef.current?.abort()
    const controller = new AbortController()
    providerRequestRef.current = controller
    setRemoteProviderLoading(true)
    try {
      const data = await api<{ models: RemoteModelOption[]; count: number }>('/profile/providers/remote-models', {
        method: 'POST',
        signal: controller.signal,
        body: JSON.stringify({
        providerId: providerEdit?.id || 0,
        provider: providerForm.provider,
        baseUrl: providerForm.baseUrl.trim(),
        apiKey: providerForm.apiKey.trim(),
        }),
      })
      if (controller.signal.aborted) return
      setRemoteProviderModels(data.models || [])
      setRemoteProviderQuery('')
      setRemoteProviderOpen(true)
      toast(`已拉取 ${data.models?.length || 0} 个模型，勾选后即可分配能力`, 'success')
    } catch (error) {
      if (!controller.signal.aborted) toast(error instanceof Error ? error.message : '模型列表拉取失败', 'error')
    } finally {
      if (providerRequestRef.current === controller) {
        providerRequestRef.current = null
        setRemoteProviderLoading(false)
      }
    }
  }

  const toggleRemoteProviderModel = (model: RemoteModelOption) => {
    const inferred = inferRemoteCapability(model.id, model.capability)
    setProviderModelConfigs((current) => {
      if (current.some((item) => item.modelId === model.id)) return current.filter((item) => item.modelId !== model.id)
      if (current.length >= 500) return current
      return [...current, {
          modelId: model.id,
          displayName: model.displayName?.trim() || model.id,
          capability: inferred?.capability || 'image',
        }]
    })
  }

  const updateProviderModel = (index: number, values: { displayName?: string; capability?: string }) => {
    setProviderModelConfigs((current) => current.map((model, modelIndex) => modelIndex === index ? { ...model, ...values } : model))
  }

  const addManualProviderModel = () => {
    const modelId = providerForm.models.trim()
    if (!modelId) return toast('请输入模型 ID', 'error')
    if (modelId.includes(',')) return toast('请逐个添加模型 ID', 'error')
    if (modelId.length > 120) return toast('模型 ID 不能超过 120 个字符', 'error')
    if (providerModelConfigs.some((model) => model.modelId === modelId)) return toast('该模型已添加，可直接修改能力', 'error')
    if (providerModelConfigs.length >= 500) return toast('最多可配置 500 个模型', 'error')
    const inferred = inferRemoteCapability(modelId)
    setProviderModelConfigs((current) => [...current, {
      modelId, displayName: inferred?.label || modelId,
      capability: inferred?.capability || providerForm.capability,
    }])
    setProviderForm((current) => ({ ...current, models: '' }))
  }

  const applyProviderModelCapability = (capability: string) => {
    if (!providerModelConfigs.length) return toast('请先添加模型', 'error')
    setProviderModelConfigs((current) => current.map((model) => ({ ...model, capability })))
    toast(`已将 ${providerModelConfigs.length} 个模型设为${CAPABILITY_LABELS[capability]}`, 'success')
  }

  const toggleProviderModel = (modelId: string) => {
    const existing = providerModelConfigs.find((model) => model.modelId === modelId)
    if (existing) {
      setProviderModelConfigs((current) => current.filter((model) => model.modelId !== modelId))
      return
    }
    const remote = remoteProviderModels.find((model) => model.id === modelId)
    if (remote) {
      toggleRemoteProviderModel(remote)
      return
    }
    setProviderModelConfigs((current) => [...current, {
      modelId, displayName: modelId, capability: inferRemoteCapability(modelId)?.capability || providerForm.capability,
    }])
    setRemoteProviderQuery(modelId)
  }

  const applyCapabilityFilter = (capability: string) => {
    if (!capability) return setRemoteProviderQuery('')
    setRemoteProviderQuery(remoteProviderModels
      .filter((model) => inferRemoteCapability(model.id, model.capability)?.capability === capability)
      .map((model) => model.id).join(','))
  }

  const selectVisibleProviderModels = () => {
    setProviderModelConfigs((current) => {
      const next = [...current]
      visibleRemoteProviderModels.forEach((model) => {
        if (next.length >= 500 || next.some((item) => item.modelId === model.id)) return
        next.push({
          modelId: model.id,
          displayName: model.displayName?.trim() || model.id,
          capability: inferRemoteCapability(model.id, model.capability)?.capability || 'image',
        })
      })
      return next
    })
  }

  const providerPayload = (enabled = providerForm.enabled) => ({
    ...providerForm,
    displayName: providerForm.displayName.trim(),
    baseUrl: providerForm.baseUrl.trim(),
    models: providerModelConfigs.map((model) => model.modelId).join(','),
    capability: providerModelConfigs[0]?.capability || providerForm.capability,
    modelConfigs: providerModelConfigs,
    enabled,
  })

  const saveProvider = async () => {
    if (providerSaveRef.current || busy) return
    if (!providerForm.displayName.trim()) return toast('供应商名称不能为空', 'error')
    if (!providerForm.baseUrl.trim()) return toast('Base URL 不能为空', 'error')
    if (!providerModelConfigs.length) return toast('请拉取或手动添加至少一个模型', 'error')
    if (providerModelConfigs.some((model) => !model.modelId.trim() || !CAPABILITY_LABELS[model.capability])) {
      return toast('请为每个模型填写 ID 并选择能力类型', 'error')
    }
    if (!providerEdit && !providerForm.apiKey.trim()) return toast('请先填写 API Key', 'error')
    providerSaveRef.current = true
    setBusy(true)
    try {
      const body = providerPayload()
      if (providerEdit) await put(`/profile/providers/${providerEdit.id}`, body)
      else await post('/profile/providers', body)
      const catalog = await api<{ custom: unknown[] }>('/models/catalog').catch(() => null)
      window.dispatchEvent(new CustomEvent('sparkstudio:models-updated'))
      await load()
      setProviderOpen(false)
      toast(catalog ? '模型配置已保存，创作台已同步更新' : '模型配置已保存；创作台将在下次加载时同步', catalog ? 'success' : 'default')
    } catch (error) {
      toast(error instanceof Error ? error.message : '自有模型保存失败', 'error')
    } finally {
      providerSaveRef.current = false
      setBusy(false)
    }
  }

  const openWechat = (wechat?: WechatAccount) => {
    setWechatEdit(wechat || null)
    setWechatForm({
      accountName: wechat?.accountName || '',
      appId: wechat?.appId || '',
      appSecret: '',
      enabled: wechat?.enabled ?? true,
    })
    setWechatOpen(true)
  }

  const saveWechat = async () => {
    if (!wechatForm.accountName.trim() || !wechatForm.appId.trim()) return toast('公众号名称与 AppID 不能为空', 'error')
    setBusy(true)
    try {
      const body = { ...wechatForm, accountName: wechatForm.accountName.trim(), appId: wechatForm.appId.trim() }
      if (wechatEdit) await put(`/profile/wechats/${wechatEdit.id}`, body)
      else await post('/profile/wechats', body)
      await load()
      setWechatOpen(false)
      toast(wechatEdit ? '公众号绑定已更新' : '公众号绑定成功', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '公众号绑定失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const removeProvider = async (id: number) => {
    try {
      await del(`/profile/providers/${id}`)
      setProviders((current) => current.filter((item) => item.id !== id))
      setConfirmDelete(null)
      toast('自有模型配置已删除')
    } catch (error) {
      toast(error instanceof Error ? error.message : '删除失败', 'error')
    }
  }

  const removeWechat = async (id: number) => {
    try {
      await del(`/profile/wechats/${id}`)
      setWechats((current) => current.filter((item) => item.id !== id))
      setConfirmDelete(null)
      toast('公众号绑定已解除')
    } catch (error) {
      toast(error instanceof Error ? error.message : '解绑失败', 'error')
    }
  }

  const toggleProvider = async (provider: UserProvider) => {
    try {
      const modelConfigs = provider.modelConfigs?.length
        ? provider.modelConfigs
        : (provider.models || '')
            .split(',')
            .map((model) => model.trim())
            .filter(Boolean)
            .map((modelId) => ({ modelId, displayName: modelId, capability: provider.capability || 'image' }))
      await put(`/profile/providers/${provider.id}`, {
        provider: provider.provider,
        displayName: provider.displayName,
        baseUrl: provider.baseUrl,
        models: provider.models,
        capability: provider.capability || modelConfigs[0]?.capability || 'image',
        modelConfigs,
        apiKey: '',
        secretKey: '',
        enabled: !provider.enabled,
      })
      window.dispatchEvent(new CustomEvent('sparkstudio:models-updated'))
      await load()
      toast(provider.enabled ? '自有模型配置已停用' : '自有模型配置已启用', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '切换模型状态失败', 'error')
    }
  }

  const maskedPhone = user ? user.phone.replace(/^(\d{3})\d{4}(\d{4})$/, '$1****$2') : ''

  return (
    <section id="view-profile" className="view-section active" aria-label="个人中心与绑定">
      <div className="page-head">
        <div>
          <h1 className="page-title">个人中心与第三方绑定</h1>
          <p className="page-sub">管理个人账号密码、自有大模型供应商（直连免积分）及微信公众号绑定配置。</p>
        </div>
      </div>

      <div className="grid-2">
        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>账号与安全设置</h2>
              <span className="badge badge-success">已认证用户</span>
            </div>
            <div className="profile-avatar-row">
              <UserAvatar src={avatarPreview || user.avatarUrl} name={user.nickname} size={64} />
              <div className="profile-avatar-copy">
                <strong>个人头像</strong>
                <p id="avatar-upload-hint">支持 JPG / PNG，单张不超过 5 MB；上传后会同步到侧栏和手机顶栏。</p>
                <div className="profile-avatar-actions">
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => avatarInputRef.current?.click()} disabled={uploadingAvatar}>
                    {avatarPreview ? '重新选择' : '选择图片'}
                  </button>
                  {avatarPreview ? (
                    <>
                      <button type="button" className="btn btn-primary btn-sm" onClick={() => void uploadAvatar()} disabled={uploadingAvatar}>
                        {uploadingAvatar ? '上传中…' : '上传头像'}
                      </button>
                      <button type="button" className="btn btn-outline btn-sm" onClick={resetAvatarSelection} disabled={uploadingAvatar}>
                        取消
                      </button>
                    </>
                  ) : null}
                </div>
                {avatarError ? <span className="profile-avatar-error" role="alert">{avatarError}</span> : null}
              </div>
              <input
                ref={avatarInputRef}
                type="file"
                accept="image/jpeg,image/png"
                aria-describedby="avatar-upload-hint"
                hidden
                onChange={(event) => {
                  selectAvatar(event.target.files?.[0])
                  event.target.value = ''
                }}
              />
            </div>
            <div className="grid-2" style={{ gap: 12, marginTop: 8 }}>
              <label className="field">
                <span className="field-label">注册手机号</span>
                <input className="input tabular" value={maskedPhone} disabled />
              </label>
              <label className="field">
                <span className="field-label">昵称</span>
                <input className="input" value={nickname} onChange={(event) => setNickname(event.target.value)} />
              </label>
            </div>
            <div className="field">
              <span className="field-label">修改登录密码</span>
              <div className="grid-2" style={{ gap: 10 }}>
                <input className="input" type="password" aria-label="当前密码" value={oldPassword} onChange={(event) => setOldPassword(event.target.value)} placeholder="当前密码" />
                <input className="input" type="password" aria-label="新密码" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} placeholder="新密码（至少 8 位）" />
              </div>
            </div>
            <div style={{ background: 'var(--bg)', border: '1px solid var(--border)', borderRadius: 10, padding: '10px 12px', fontSize: 12.5, color: 'var(--muted)' }}>
              {config?.registration.smsRequired
                ? '短信验证码已开启；如需找回密码，请联系管理员或使用后台重置。'
                : config?.registration.contactAdmin || '短信验证码关闭时，忘记密码请联系管理员在后台为您重置密码。'}
            </div>
          </div>
          <div className="card-footer-stick">
            <button
              type="button"
              className="btn btn-outline btn-sm"
              onClick={() => {
                logout()
                navigate('/login')
              }}
            >
              退出登录 / 切换登录页
            </button>
            <button type="button" className="btn btn-primary btn-sm" onClick={() => void saveAccount()} disabled={busy}>
              {busy ? '保存中…' : '保存账号设置'}
            </button>
          </div>
        </div>

        <div className="aligned-card">
          <div className="card-body-flex">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>我的微信公众号绑定</h2>
              <button type="button" className="btn btn-primary btn-sm" onClick={() => openWechat()}>
                + 绑定公众号
              </button>
            </div>
            <div style={{ background: '#EFF6FF', border: '1px solid #BFDBFE', borderRadius: 10, padding: '10px 14px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
              <div style={{ fontSize: 12.5, color: '#1E40AF', flex: 1, minWidth: 0, lineHeight: 1.5 }}>
                <strong>服务器出口公网 IP：</strong>
                <code className="tabular">{egressIp || '未配置'}</code>
                （遇 40164 请加白名单；发布报 89506 请补全封面摘要）
              </div>
              <button type="button" className="btn btn-outline btn-sm" style={{ flexShrink: 0 }} onClick={() => void copyIp()}>
                复制 IP
              </button>
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 4 }}>
              {wechats.length ? (
                wechats.map((wechat) => (
                  <div key={wechat.id} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap', padding: '10px 12px', border: '1px solid var(--border)', borderRadius: 10, background: 'var(--bg)' }}>
                    <div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                        <strong>{wechat.accountName}</strong>
                        <span className={`badge ${wechat.enabled && wechat.hasSecret ? 'badge-success' : ''}`}>
                          {wechat.enabled ? (wechat.hasSecret ? '配置正常' : '待补全密钥') : '已停用'}
                        </span>
                      </div>
                      <div className="help-text tabular">AppID: {wechat.appId}</div>
                    </div>
                    <div style={{ display: 'flex', gap: 6 }}>
                      <button type="button" className="btn btn-outline btn-sm" onClick={() => openWechat(wechat)}>
                        编辑
                      </button>
                      <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setConfirmDelete({ type: 'wechat', id: wechat.id, label: wechat.accountName })}>
                        解绑
                      </button>
                    </div>
                  </div>
                ))
              ) : (
                <div className="help-text" style={{ padding: '18px 0', textAlign: 'center' }}>
                  尚未绑定公众号。绑定后可将生成的图文长文推送到草稿箱。
                </div>
              )}
            </div>
          </div>
        </div>
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>我的自有大模型供应商（调用 0 积分）</h2>
            <p className="page-sub">可自由新增多套个人模型接口；密钥由服务端 AES-GCM 加密存储且不回显，Base URL 强制公网 HTTPS（防 SSRF）。</p>
          </div>
          <button type="button" className="btn btn-accent" onClick={() => openProvider()}>
            + 新增自有大模型
          </button>
        </div>
        <div className="grid-4">
          {providers.map((provider) => (
            <article key={provider.id} className="aligned-card">
              <div className="card-body-flex">
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <strong style={{ fontSize: 15 }}>{provider.displayName}</strong>
                  <span className={`badge ${provider.enabled ? 'badge-success' : ''}`}>{provider.enabled ? '已启用' : '已停用'}</span>
                </div>
                <div className="help-text">
                  协议：<code>{provider.provider}</code> · 密钥：{provider.hasApiKey ? '已加密保存' : '未配置'}
                </div>
                <div className="help-text" style={{ wordBreak: 'break-all' }}>{provider.baseUrl}</div>
                <div className="chip-row" style={{ marginTop: 4 }}>
                  {(provider.modelConfigs?.length ? provider.modelConfigs : provider.models.split(',')
                    .map((model) => model.trim()).filter(Boolean)
                    .map((modelId) => ({ modelId, displayName: modelId, capability: provider.capability })))
                    .map((model) => (
                      <span key={model.modelId} className="badge">
                        {model.modelId} ({CAPABILITY_LABELS[model.capability] || model.capability})
                      </span>
                    ))}
                </div>
              </div>
              <div className="card-footer-stick">
                <div style={{ display: 'flex', gap: 6 }}>
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => void toggleProvider(provider)}>
                    {provider.enabled ? '停用' : '启用'}
                  </button>
                  <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setConfirmDelete({ type: 'provider', id: provider.id, label: provider.displayName })}>
                    删除
                  </button>
                </div>
                <button type="button" className="btn btn-outline btn-sm" onClick={() => openProvider(provider)}>
                  编辑 / 拉取模型
                </button>
              </div>
            </article>
          ))}
          <button
            type="button"
            className="aligned-card"
            style={{ borderStyle: 'dashed', borderWidth: 1.5, alignItems: 'center', justifyContent: 'center', textAlign: 'center', minHeight: 200, background: 'var(--bg)', gap: 10 }}
            onClick={() => openProvider()}
          >
            <span style={{ width: 42, height: 42, borderRadius: 12, background: 'var(--accent-soft)', color: 'var(--accent)', display: 'grid', placeItems: 'center' }}>
              +
            </span>
            <strong style={{ fontSize: 14.5 }}>新增个人大模型供应商</strong>
            <span className="help-text">支持 OpenAI / 火山方舟 / 可灵 / DeepSeek 等协议，直连免积分</span>
          </button>
        </div>
      </div>

      <Modal
        wide
        closeDisabled={busy || remoteProviderLoading}
        open={providerOpen}
        title={providerEdit ? '编辑自有大模型供应商' : '新增自有大模型供应商'}
        onClose={closeProvider}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={closeProvider} disabled={busy}>
              取消
            </button>
            <button type="button" className="btn btn-accent" onClick={() => void saveProvider()} disabled={busy || remoteProviderLoading}>
              {busy ? '保存中…' : '保存配置'}
            </button>
          </>
        }
      >
        <div className="grid-2">
          <div className="field">
            <span className="field-label">协议类型</span>
            <Select
              className="select"
              value={providerForm.provider}
              onChange={(event) => {
                const provider = event.target.value
                const presets = ['https://api.openai.com/v1', 'https://generativelanguage.googleapis.com/v1beta', 'https://ark.cn-beijing.volces.com/api/v3', 'https://dashscope.aliyuncs.com/compatible-mode/v1']
                const baseUrl = provider === 'google' ? 'https://generativelanguage.googleapis.com/v1beta'
                  : provider === 'volcengine' ? 'https://ark.cn-beijing.volces.com/api/v3'
                  : provider === 'aliyun' ? 'https://dashscope.aliyuncs.com/compatible-mode/v1'
                  : 'https://api.openai.com/v1'
                setProviderForm((current) => ({ ...current, provider, baseUrl: !current.baseUrl.trim() || presets.includes(current.baseUrl.trim()) ? baseUrl : current.baseUrl }))
                invalidateProviderModels()
              }}
            >
              {PROVIDER_PRESETS.map((preset) => (
                <option key={preset.value} value={preset.value}>
                  {preset.label}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <span className="field-label">显示名称</span>
            <input className="input" value={providerForm.displayName} onChange={(event) => setProviderForm((current) => ({ ...current, displayName: event.target.value }))} placeholder="如：我的 OpenAI 主账号" />
          </div>
        </div>
        <div className="field">
          <span className="field-label">Base URL（必须公网 HTTPS）</span>
          <input
            className="input"
            value={providerForm.baseUrl}
            onChange={(event) => {
              setProviderForm((current) => ({ ...current, baseUrl: event.target.value }))
              invalidateProviderModels()
            }}
            placeholder="https://api.openai.com/v1"
          />
        </div>
        <div className="field">
          <span className="field-label">
            <span>模型 ID</span>
            <button
              type="button"
              className="field-link-button"
              onClick={() => void pullProviderModels()}
              disabled={remoteProviderLoading || busy}
            >
              {remoteProviderLoading ? '拉取中…' : remoteProviderModels.length ? '重新拉取模型列表' : '拉取模型列表'}
            </button>
          </span>
          <div className="provider-model-input">
            <input
              className="input tabular"
              value={providerForm.models}
              onChange={(event) => setProviderForm((current) => ({ ...current, models: event.target.value }))}
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  event.preventDefault()
                  addManualProviderModel()
                }
              }}
              placeholder="输入一个模型 ID，如 gpt-image-1"
              aria-label="手动输入模型 ID"
              maxLength={120}
              disabled={busy}
            />
            <button type="button" className="btn btn-outline" onClick={addManualProviderModel} disabled={busy || !providerForm.models.trim()}>添加</button>
          </div>
          <span className="help-text">拉取列表后勾选模型，或逐个手动添加；每个模型的能力可分别设置。</span>
        </div>
        {remoteProviderOpen || remoteProviderLoading ? (
          <div className="remote-model-panel">
            <div className="remote-model-toolbar">
              <div>
                <strong>接口可用模型</strong>
                <span className="help-text">{remoteProviderLoading ? '正在使用当前接口密钥读取模型…' : `已读取 ${remoteProviderModels.length} 个，可多选并修改能力`}</span>
              </div>
              <button type="button" className="btn btn-outline btn-sm" onClick={() => setRemoteProviderOpen(false)} disabled={remoteProviderLoading}>
                收起
              </button>
            </div>
            <div className="provider-model-filters">
              <input
                className="input"
                value={remoteProviderQuery}
                onChange={(event) => setRemoteProviderQuery(event.target.value)}
                placeholder="搜索模型 ID 或名称"
                aria-label="搜索接口模型"
                disabled={remoteProviderLoading}
              />
              <Select className="select" value="" onChange={(event) => applyCapabilityFilter(event.target.value)} aria-label="按能力筛选模型" disabled={remoteProviderLoading}>
                <option value="">全部能力</option>
                {Object.entries(CAPABILITY_LABELS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
              </Select>
              <button type="button" className="btn btn-outline" onClick={selectVisibleProviderModels} disabled={remoteProviderLoading || !visibleRemoteProviderModels.length}>选择当前结果</button>
            </div>
            <div className="remote-model-list provider-model-list" aria-busy={remoteProviderLoading}>
              {remoteProviderLoading ? <div className="remote-model-empty" role="status">正在拉取模型列表，请稍候…</div> :
              visibleRemoteProviderModels.length ? visibleRemoteProviderModels.map((model) => {
                const selected = providerModelConfigs.some((item) => item.modelId === model.id)
                const inferred = inferRemoteCapability(model.id, model.capability)
                return (
                  <label
                    key={model.id}
                    htmlFor={`provider-model-${model.id}`}
                    className={`remote-model-option ${selected ? 'selected' : ''}`}
                  >
                    <input id={`provider-model-${model.id}`} type="checkbox" checked={selected} onChange={() => toggleRemoteProviderModel(model)} aria-label={`选择模型 ${model.id}`} />
                    <span className="remote-model-copy">
                      <strong>{model.displayName || model.id}</strong>
                      <span>{model.id}{model.ownedBy ? ` · ${model.ownedBy}` : ''}</span>
                    </span>
                    <span className={`badge ${selected ? 'badge-accent' : ''}`}>{selected ? '已选择' : inferred?.label || '待分配'}</span>
                  </label>
                )
              }) : <div className="remote-model-empty">没有匹配的模型，请调整搜索词或手动填写模型 ID。</div>}
            </div>
          </div>
        ) : null}
        <div className="grid-2">
          <div className="field">
            <span className="field-label">API Key（留空不修改）</span>
            <input
              className="input"
              type="password"
              value={providerForm.apiKey}
              onChange={(event) => {
                setProviderForm((current) => ({ ...current, apiKey: event.target.value }))
                invalidateProviderModels()
              }}
              placeholder={providerEdit?.hasApiKey ? '********（已配置）' : 'sk-...'}
            />
          </div>
          <div className="field">
            <span className="field-label">Secret Key（可选）</span>
            <input className="input" type="password" value={providerForm.secretKey} onChange={(event) => setProviderForm((current) => ({ ...current, secretKey: event.target.value }))} placeholder={providerEdit?.hasSecretKey ? '********（已配置）' : '可选'} />
          </div>
        </div>
        <section className="provider-models-config" aria-label="已添加模型与能力">
          <div className="provider-models-heading">
            <div>
              <strong>模型能力分配</strong>
              <span className="help-text" role="status">已添加 {providerModelConfigs.length} 个模型 · 保存后同步到创作台</span>
            </div>
            <Select className="select" value="" onChange={(event) => applyProviderModelCapability(event.target.value)} disabled={busy || !providerModelConfigs.length} aria-label="批量设置模型能力">
              <option value="">批量设置能力</option>
              {Object.entries(CAPABILITY_LABELS).map(([value, label]) => <option key={value} value={value}>全部设为{label}</option>)}
            </Select>
          </div>
          <div className="provider-model-chips">
            {providerModelConfigs.map((model) => (
              <button key={model.modelId} type="button" className={`provider-model-chip ${remoteProviderQuery.split(',').map((term) => term.trim()).includes(model.modelId) ? 'selected' : ''}`} onClick={() => toggleProviderModel(model.modelId)} disabled={busy}>
                <span>{model.modelId}</span>
                <small>{CAPABILITY_LABELS[model.capability]}</small>
              </button>
            ))}
          </div>
          {providerModelConfigs.length ? (
            <div className="provider-model-assignments">
              {providerModelConfigs.map((model, index) => (
                <div className="provider-model-assignment" key={model.modelId}>
                  <code title={model.modelId}>{model.modelId}</code>
                  <input className="input" value={model.displayName} maxLength={120} onChange={(event) => updateProviderModel(index, { displayName: event.target.value })} placeholder="模型显示名称" aria-label={`${model.modelId} 的显示名称`} disabled={busy} />
                  <Select className="select" value={model.capability} onChange={(event) => updateProviderModel(index, { capability: event.target.value })} aria-label={`${model.modelId} 的能力类型`} disabled={busy}>
                    {Object.entries(CAPABILITY_LABELS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                  </Select>
                  <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setProviderModelConfigs((current) => current.filter((_, modelIndex) => modelIndex !== index))} disabled={busy}>移除</button>
                </div>
              ))}
            </div>
          ) : <div className="remote-model-empty">尚未添加模型。请先拉取模型列表或手动输入模型 ID。</div>}
        </section>
        <div className="switch-row">
          <div>
            <strong>启用配置</strong>
            <div className="help-text">停用后不会出现在模型下拉框</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={providerForm.enabled}
            className={`toggle-pill ${providerForm.enabled ? 'on' : ''}`}
            onClick={() => setProviderForm((current) => ({ ...current, enabled: !current.enabled }))}
            aria-label="切换自有模型启用"
            disabled={busy}
          />
        </div>
        <div className="help-text">安全提示：Base URL 指向公网域名；服务端会拒绝回环、内网地址和 HTTP 协议（开发环境例外）。</div>
      </Modal>

      <Modal
        open={wechatOpen}
        title={wechatEdit ? '编辑公众号绑定' : '绑定微信公众号'}
        onClose={() => setWechatOpen(false)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setWechatOpen(false)}>
              取消
            </button>
            <button type="button" className="btn btn-accent" onClick={() => void saveWechat()} disabled={busy}>
              {busy ? '保存中…' : '保存绑定'}
            </button>
          </>
        }
      >
        <div className="field">
          <span className="field-label">公众号名称</span>
          <input className="input" value={wechatForm.accountName} onChange={(event) => setWechatForm((current) => ({ ...current, accountName: event.target.value }))} placeholder="如：星芒生活方式" />
        </div>
        <div className="field">
          <span className="field-label">AppID</span>
          <input className="input tabular" value={wechatForm.appId} onChange={(event) => setWechatForm((current) => ({ ...current, appId: event.target.value }))} placeholder="wx..." />
        </div>
        <div className="field">
          <span className="field-label">AppSecret（留空不修改）</span>
          <input className="input" type="password" value={wechatForm.appSecret} onChange={(event) => setWechatForm((current) => ({ ...current, appSecret: event.target.value }))} placeholder={wechatEdit?.hasSecret ? '********（已配置）' : '请输入 AppSecret'} />
        </div>
        <div className="switch-row">
          <div>
            <strong>启用该公众号</strong>
            <div className="help-text">停用后不会出现在文章推送列表</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={wechatForm.enabled}
            className={`toggle-pill ${wechatForm.enabled ? 'on' : ''}`}
            onClick={() => setWechatForm((current) => ({ ...current, enabled: !current.enabled }))}
            aria-label="切换公众号启用"
            disabled={busy}
          />
        </div>
      </Modal>

      <ConfirmModal
        open={Boolean(confirmDelete)}
        title={confirmDelete?.type === 'wechat' ? '解除公众号绑定' : '删除自有模型配置'}
        description={`确认操作「${confirmDelete?.label || ''}」？此操作不可撤销。`}
        confirmText="确认操作"
        danger
        onCancel={() => setConfirmDelete(null)}
        onConfirm={() => {
          if (!confirmDelete) return
          if (confirmDelete.type === 'provider') void removeProvider(confirmDelete.id)
          if (confirmDelete.type === 'wechat') void removeWechat(confirmDelete.id)
        }}
      />
    </section>
  )
}
