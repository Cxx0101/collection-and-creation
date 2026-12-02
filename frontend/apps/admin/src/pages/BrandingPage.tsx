import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api'
import { DEFAULT_SITE_NAME, useAdmin, type Branding } from '../AppContext'
import { ShieldIcon } from '../icons'

type ImageSlot = 'logo' | 'favicon'

const MAX_IMAGE_BYTES = 5 * 1024 * 1024

export default function BrandingPage() {
  const { toast, setBranding } = useAdmin()
  const [name, setName] = useState('')
  const [nameError, setNameError] = useState('')
  const [logoPreview, setLogoPreview] = useState('')
  const [faviconPreview, setFaviconPreview] = useState('')
  const [logoFile, setLogoFile] = useState<File | null>(null)
  const [faviconFile, setFaviconFile] = useState<File | null>(null)
  const [logoRemove, setLogoRemove] = useState(false)
  const [faviconRemove, setFaviconRemove] = useState(false)
  const [imageError, setImageError] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const nameRef = useRef<HTMLInputElement>(null)
  const logoInputRef = useRef<HTMLInputElement>(null)
  const faviconInputRef = useRef<HTMLInputElement>(null)
  const logoObjectRef = useRef('')
  const faviconObjectRef = useRef('')

  const clearObjectPreviews = useCallback(() => {
    if (logoObjectRef.current) URL.revokeObjectURL(logoObjectRef.current)
    if (faviconObjectRef.current) URL.revokeObjectURL(faviconObjectRef.current)
    logoObjectRef.current = ''
    faviconObjectRef.current = ''
  }, [])

  const applyBranding = useCallback((data: Branding) => {
    clearObjectPreviews()
    setName(data.name)
    setLogoPreview(data.logoUrl)
    setFaviconPreview(data.faviconUrl)
    setLogoFile(null)
    setFaviconFile(null)
    setLogoRemove(false)
    setFaviconRemove(false)
  }, [clearObjectPreviews])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      applyBranding(await api<Branding>('/admin/branding'))
      setImageError('')
    } catch (error) {
      setImageError(error instanceof Error ? error.message : '网站品牌加载失败')
    } finally {
      setLoading(false)
    }
  }, [applyBranding])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => () => clearObjectPreviews(), [clearObjectPreviews])

  const chooseImage = (slot: ImageSlot, file?: File) => {
    if (!file) return
    setImageError('')
    if (!['image/jpeg', 'image/png'].includes(file.type)) {
      setImageError('请选择 JPG 或 PNG 图片')
      return
    }
    if (file.size > MAX_IMAGE_BYTES) {
      setImageError('图片不能超过 5 MB')
      return
    }
    const target = slot === 'logo' ? logoObjectRef : faviconObjectRef
    if (target.current) URL.revokeObjectURL(target.current)
    const preview = URL.createObjectURL(file)
    target.current = preview
    if (slot === 'logo') {
      setLogoPreview(preview)
      setLogoFile(file)
      setLogoRemove(false)
    } else {
      setFaviconPreview(preview)
      setFaviconFile(file)
      setFaviconRemove(false)
    }
  }

  const removeImage = (slot: ImageSlot) => {
    setImageError('')
    const target = slot === 'logo' ? logoObjectRef : faviconObjectRef
    if (target.current) URL.revokeObjectURL(target.current)
    target.current = ''
    if (slot === 'logo') {
      setLogoPreview('')
      setLogoFile(null)
      setLogoRemove(true)
    } else {
      setFaviconPreview('')
      setFaviconFile(null)
      setFaviconRemove(true)
    }
  }

  const save = async () => {
    const cleanName = name.trim()
    if (!cleanName) {
      setNameError('请填写网站名称')
      nameRef.current?.focus()
      return
    }
    setNameError('')
    setImageError('')
    const form = new FormData()
    form.set('name', cleanName)
    if (logoFile) form.set('logo', logoFile)
    if (faviconFile) form.set('favicon', faviconFile)
    if (logoRemove) form.set('removeLogo', 'true')
    if (faviconRemove) form.set('removeFavicon', 'true')
    setSaving(true)
    try {
      const data = await api<Branding>('/admin/branding', { method: 'PUT', body: form })
      applyBranding(data)
      setBranding(data)
      toast('网站品牌已更新，前台刷新后生效', 'success')
    } catch (error) {
      setImageError(error instanceof Error ? error.message : '网站品牌保存失败')
    } finally {
      setSaving(false)
    }
  }

  const displayName = name.trim() || DEFAULT_SITE_NAME

  return (
    <section className="view-section active">
      <div className="page-head">
        <div>
          <h1 className="page-title">网站品牌与前台图标</h1>
          <p className="page-sub">统一配置前台站名、侧栏 Logo 和浏览器标签页图标，保存后所有访客刷新即可看到。</p>
        </div>
        <button type="submit" form="branding-form" className="btn btn-primary" disabled={saving || loading}>
          {saving ? '正在保存…' : '保存品牌设置'}
        </button>
      </div>

      {imageError ? <div className="branding-error" role="alert">{imageError}</div> : null}

      <form id="branding-form" className="branding-layout" onSubmit={(event) => {
        event.preventDefault()
        if (!saving && !loading) void save()
      }}>
        <div className="aligned-card branding-settings-card">
          <div className="card-body-flex">
            <div>
              <h2>基础信息</h2>
              <p className="help-text">站名会用于后台顶栏、前台侧栏、登录页、手机顶栏和浏览器标题。</p>
            </div>
            <div className="field">
              <label className="field-label" htmlFor="branding-name">网站名称</label>
              <input
                ref={nameRef}
                id="branding-name"
                className={`input${nameError ? ' invalid' : ''}`}
                value={name}
                disabled={saving || loading}
                maxLength={64}
                onChange={(event) => {
                  setName(event.target.value)
                  if (event.target.value.trim()) setNameError('')
                }}
                aria-invalid={Boolean(nameError)}
                aria-describedby={nameError ? 'branding-name-error' : 'branding-name-hint'}
                placeholder="例如：星芒创作 SparkStudio"
              />
              {nameError ? <span className="branding-field-error" id="branding-name-error">{nameError}</span> : (
                <span className="help-text" id="branding-name-hint">最多 64 个字符。</span>
              )}
            </div>

            <div className="branding-browser-preview" aria-label="浏览器标题预览">
              <div className="branding-browser-tab">
                <span className="branding-favicon">
                  {faviconPreview ? <img src={faviconPreview} alt="" /> : <ShieldIcon size={13} />}
                </span>
                <span>{displayName} · AI 内容创作平台</span>
              </div>
            </div>
          </div>
        </div>

        <div className="aligned-card branding-media-card">
          <div className="card-body-flex">
            <div>
              <h2>品牌图像</h2>
              <p className="help-text">支持 JPG 或 PNG，单张最多 5 MB。建议使用方形图片。</p>
            </div>

            <div className="branding-media-grid">
              <div className="branding-media-item">
                <div className="branding-media-head">
                  <div>
                    <strong>网站 Logo</strong>
                    <span>显示在前台侧栏与登录页</span>
                  </div>
                </div>
                <div className="branding-media-stage">
                  {logoPreview ? <img src={logoPreview} alt="网站 Logo 预览" /> : <span className="branding-media-empty"><ShieldIcon size={22} /><span>尚未上传</span></span>}
                </div>
                <div className="branding-media-actions">
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => logoInputRef.current?.click()} disabled={saving || loading} aria-label="选择网站 Logo">选择图片</button>
                  {logoPreview ? <button type="button" className="btn btn-outline btn-sm" onClick={() => removeImage('logo')} disabled={saving || loading}>恢复默认</button> : null}
                </div>
                <input
                  ref={logoInputRef}
                  type="file"
                  accept="image/jpeg,image/png"
                  hidden
                  onChange={(event) => {
                    chooseImage('logo', event.target.files?.[0])
                    event.target.value = ''
                  }}
                />
              </div>

              <div className="branding-media-item">
                <div className="branding-media-head">
                  <div>
                    <strong>浏览器标签页图标</strong>
                    <span>显示在标签页与收藏夹</span>
                  </div>
                </div>
                <div className="branding-media-stage is-favicon">
                  {faviconPreview ? <img src={faviconPreview} alt="标签页图标预览" /> : <span className="branding-media-empty"><ShieldIcon size={22} /><span>尚未上传</span></span>}
                </div>
                <div className="branding-media-actions">
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => faviconInputRef.current?.click()} disabled={saving || loading} aria-label="选择标签页图标">选择图片</button>
                  {faviconPreview ? <button type="button" className="btn btn-outline btn-sm" onClick={() => removeImage('favicon')} disabled={saving || loading}>恢复默认</button> : null}
                </div>
                <input
                  ref={faviconInputRef}
                  type="file"
                  accept="image/jpeg,image/png"
                  hidden
                  onChange={(event) => {
                    chooseImage('favicon', event.target.files?.[0])
                    event.target.value = ''
                  }}
                />
              </div>
            </div>

            <div className="branding-sidebar-preview">
              <span className="branding-sidebar-preview-label">前台侧栏预览</span>
              <div className="branding-sidebar-brand">
                <span className={`branding-sidebar-logo${logoPreview ? ' has-image' : ''}`}>
                  {logoPreview ? <img src={logoPreview} alt="" /> : <ShieldIcon size={17} />}
                </span>
                <strong title={displayName}>{displayName}</strong>
              </div>
            </div>
          </div>
        </div>
      </form>
    </section>
  )
}
