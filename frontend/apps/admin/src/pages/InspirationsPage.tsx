import { useCallback, useEffect, useRef, useState } from 'react'
import { api, put } from '../api'
import { useAdmin } from '../AppContext'
import { Confirm, Empty, Modal } from '../components'
import { CpuIcon, PlusIcon } from '../icons'
import { Select } from '../Select'

const WORK_TYPES = {
  single_image: { label: '单图', limit: 1, hint: '上传 1 张 JPG / PNG / WebP / GIF，20 MB 以内。' },
  image: { label: '图片组（共用一套提示词）', limit: 12, hint: '最多 12 张，JPG / PNG / WebP / GIF，单张 20 MB 以内。' },
  video: { label: '视频', limit: 1, hint: '上传 1 条 MP4 / WebM，200 MB 以内。' },
}
type WorkKind = keyof typeof WORK_TYPES

type Card = {
  id: number
  title: string
  category: string
  kind: WorkKind
  mediaCount: number
  coverUrl: string
  published: boolean
  reviewStatus: string
  reviewNote: string
  submittedName?: string
  submittedAt?: string
  submitter?: { id: number; phone: string; nickname?: string }
}

type Media = { id: string; name: string; url: string }
type Detail = Card & { prompt: string; media: Media[]; coverIndex: number; revision: number }
type DraftItem = { key: string; name: string; preview: string; file?: File }
type Analysis = { title: string; prompt: string }
type UploadSettings = { enabled: boolean; title: string; content: string }
type SettingsPayload = { settings: Record<string, string> }

type Draft = {
  id: number
  title: string
  category: string
  kind: WorkKind
  prompt: string
  coverIndex: number
  revision: number
  published: boolean
  media: DraftItem[]
}

const emptyDraft = (): Draft => ({
  id: 0,
  title: '',
  category: '',
  kind: 'image',
  prompt: '',
  coverIndex: 0,
  revision: 0,
  published: false,
  media: [],
})

function normalizeDetail(detail: Detail): Draft {
  return {
    id: detail.id,
    title: detail.title,
    category: detail.category,
    kind: detail.kind,
    prompt: detail.prompt,
    coverIndex: detail.coverIndex,
    revision: detail.revision,
    published: detail.published,
    media: detail.media.map((item) => ({ key: item.id, name: item.name, preview: item.url })),
  }
}

function mediaForm(draft: Draft) {
  const form = new FormData()
  form.set('kind', draft.kind)
  form.set('mediaOrder', JSON.stringify(draft.media.map((item) => item.key)))
  for (const item of draft.media) {
    if (item.file) form.append('files', item.file)
  }
  return form
}

function saveDraft(draft: Draft, published: boolean) {
  const form = mediaForm(draft)
  form.set('title', draft.title.trim())
  form.set('category', draft.category.trim())
  form.set('prompt', draft.prompt.trim())
  form.set('published', String(published))
  form.set('revision', String(draft.revision))
  form.set('coverIndex', String(draft.coverIndex))
  return api<Detail>(draft.id ? `/admin/inspirations/${draft.id}` : '/admin/inspirations', {
    method: draft.id ? 'PUT' : 'POST',
    body: form,
  })
}

export default function InspirationsPage() {
  const { toast } = useAdmin()
  const [items, setItems] = useState<Card[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState('')
  const [editing, setEditing] = useState<Draft | null>(null)
  const [loadingEdit, setLoadingEdit] = useState(false)
  const [saving, setSaving] = useState(false)
  const [analyzing, setAnalyzing] = useState(false)
  const [confirmAnalysis, setConfirmAnalysis] = useState(false)
  const [error, setError] = useState('')
  const [statusTarget, setStatusTarget] = useState<Card | null>(null)
  const [uploadSettings, setUploadSettings] = useState<UploadSettings | null>(null)
  const [policyOpen, setPolicyOpen] = useState(false)
  const [policyDraft, setPolicyDraft] = useState<UploadSettings>({ enabled: false, title: '', content: '' })
  const [policyBusy, setPolicyBusy] = useState(false)
  const [policyError, setPolicyError] = useState('')
  const [categories, setCategories] = useState<string[]>([])
  const [categoryDraft, setCategoryDraft] = useState('')
  const [categoryBusy, setCategoryBusy] = useState(false)
  const [categoryError, setCategoryError] = useState('')
  const [settingsError, setSettingsError] = useState('')
  const [reviewTarget, setReviewTarget] = useState<Card | null>(null)
  const [reviewAction, setReviewAction] = useState<'approve' | 'reject'>('approve')
  const [reviewNote, setReviewNote] = useState('')
  const [reviewBusy, setReviewBusy] = useState(false)
  const [reviewError, setReviewError] = useState('')
  const [previewCard, setPreviewCard] = useState<Card | null>(null)
  const [previewDetail, setPreviewDetail] = useState<Detail | null>(null)
  const [previewIndex, setPreviewIndex] = useState(0)
  const [previewLoading, setPreviewLoading] = useState(false)
  const previewRequest = useRef<AbortController | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const editRequest = useRef<AbortController | null>(null)
  const analysisRequest = useRef<AbortController | null>(null)
  const objectUrls = useRef<Set<string>>(new Set())

  const load = useCallback(async () => {
    setLoading(true)
    setListError('')
    setSettingsError('')
    const [listResult, settingsResult] = await Promise.allSettled([
      api<Card[]>('/admin/inspirations'),
      api<SettingsPayload>('/admin/settings'),
    ])
    let loadedItems: Card[] = []
    if (listResult.status === 'fulfilled') {
      loadedItems = listResult.value
      setItems(loadedItems)
    } else {
      const err = listResult.reason
      setListError(err instanceof Error ? err.message : '灵感作品加载失败')
    }
    if (settingsResult.status === 'fulfilled') {
      const settings = settingsResult.value.settings
      setUploadSettings({
        enabled: settings['inspiration.upload.enabled'] === 'true',
        title: settings['inspiration.upload.title'] || '灵感作品上传协议',
        content: settings['inspiration.upload.content'] || '',
      })
      let stored: string[] = []
      try {
        const parsed = JSON.parse(settings['inspiration.categories'] || '[]')
        if (Array.isArray(parsed)) {
          stored = parsed.filter((item): item is string => typeof item === 'string' && item.trim() !== '').map((item) => item.trim())
        }
      } catch {
        stored = []
      }
      const used = loadedItems.map((item) => item.category.trim()).filter(Boolean)
      setCategories(Array.from(new Set([...stored, ...used])))
    } else {
      const err = settingsResult.reason
      setSettingsError(err instanceof Error ? err.message : '投稿协议加载失败')
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => () => {
    editRequest.current?.abort()
    previewRequest.current?.abort()
    analysisRequest.current?.abort()
    objectUrls.current.forEach((url) => URL.revokeObjectURL(url))
  }, [])
  useEffect(() => {
    if (!analyzing) return
    const warnPendingAnalysis = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', warnPendingAnalysis)
    return () => window.removeEventListener('beforeunload', warnPendingAnalysis)
  }, [analyzing])

  const openCreate = () => {
    if (analysisRequest.current) return
    setError('')
    setEditing(emptyDraft())
  }

  const openPreview = async (item: Card) => {
    previewRequest.current?.abort()
    const request = new AbortController()
    previewRequest.current = request
    setPreviewCard(item)
    setPreviewDetail(null)
    setPreviewIndex(0)
    setPreviewLoading(true)
    try {
      const detail = await api<Detail>(`/admin/inspirations/${item.id}`, { signal: request.signal })
      if (!request.signal.aborted) {
        setPreviewDetail(detail)
        setPreviewIndex(detail.coverIndex >= 0 && detail.coverIndex < detail.media.length ? detail.coverIndex : 0)
      }
    } catch (err) {
      if (!request.signal.aborted) toast(err instanceof Error ? err.message : '作品详情加载失败', 'error')
    } finally {
      if (!request.signal.aborted) setPreviewLoading(false)
    }
  }

  const closePreview = () => {
    previewRequest.current?.abort()
    setPreviewLoading(false)
    setPreviewCard(null)
    setPreviewDetail(null)
    setPreviewIndex(0)
  }

  const openEdit = async (id: number) => {
    if (analysisRequest.current) return
    editRequest.current?.abort()
    const request = new AbortController()
    editRequest.current = request
    setLoadingEdit(true)
    setError('')
    try {
      const detail = await api<Detail>(`/admin/inspirations/${id}`, { signal: request.signal })
      if (!request.signal.aborted) setEditing(normalizeDetail(detail))
    } catch (err) {
      if (!request.signal.aborted) toast(err instanceof Error ? err.message : '作品加载失败', 'error')
    } finally {
      if (!request.signal.aborted) setLoadingEdit(false)
    }
  }

  const closeEdit = () => {
    if (saving || analyzing || analysisRequest.current || confirmAnalysis) return
    editRequest.current?.abort()
    setLoadingEdit(false)
    objectUrls.current.forEach((url) => URL.revokeObjectURL(url))
    objectUrls.current.clear()
    setEditing(null)
    setError('')
  }

  const changeKind = (kind: WorkKind) => {
    setError('')
    setEditing((current) => current && ({ ...current, kind }))
  }

  const addFiles = (files: FileList | null) => {
    if (!files?.length || !editing) return
    const picked = Array.from(files)
    if (fileInput.current) fileInput.current.value = ''
    const video = editing.kind === 'video'
    const max = WORK_TYPES[editing.kind].limit
    const size = video ? 200 : 20
    const extensions = video ? /\.(mp4|webm)$/i : /\.(jpe?g|png|webp|gif)$/i
    if (picked.length + editing.media.length > max) {
      setError(video ? '视频作品只能上传 1 条视频' : `此类型最多上传 ${max} 张图片`)
      return
    }
    const invalid = picked.find((file) => !extensions.test(file.name) || file.size < 1 || file.size > size * 1024 * 1024)
    if (invalid) {
      setError(`「${invalid.name}」格式不支持、内容为空或超过 ${size} MB`)
      return
    }
    const next = picked.map((file) => {
      const preview = URL.createObjectURL(file)
      objectUrls.current.add(preview)
      return { key: '', name: file.name, preview, file }
    })
    setError('')
    setEditing({ ...editing, media: [...editing.media, ...next] })
  }

  const moveMedia = (index: number, delta: number) => {
    setEditing((current) => {
      if (!current) return current
      const target = index + delta
      if (target < 0 || target >= current.media.length) return current
      const media = [...current.media]
      media[index] = current.media[target]
      media[target] = current.media[index]
      let coverIndex = current.coverIndex
      if (coverIndex === index) coverIndex = target
      else if (coverIndex === target) coverIndex = index
      return { ...current, media, coverIndex }
    })
  }

  const removeMedia = (index: number) => {
    if (!editing) return
    const item = editing.media[index]
    if (item?.file) {
      URL.revokeObjectURL(item.preview)
      objectUrls.current.delete(item.preview)
    }
    const media = editing.media.filter((_, itemIndex) => itemIndex !== index)
    const coverIndex = editing.coverIndex - Number(index < editing.coverIndex)
    setEditing({ ...editing, media, coverIndex: coverIndex >= media.length ? 0 : coverIndex })
  }

  const analyzeMedia = async () => {
    if (!editing?.media.length || saving || analysisRequest.current) return
    const request = new AbortController()
    analysisRequest.current = request
    setConfirmAnalysis(false)
    setAnalyzing(true)
    setError('')
    try {
      const form = mediaForm(editing)
      if (editing.id) form.set('id', String(editing.id))
      const result = await api<Analysis>('/admin/inspirations/analyze', { method: 'POST', body: form, signal: request.signal })
      if (request.signal.aborted) return
      setEditing((current) => current && ({ ...current, title: result.title, prompt: result.prompt }))
      toast(editing.kind === 'video' ? '已填入作品标题和分镜脚本' : '已填入作品标题和提示词', 'success')
    } catch (err) {
      if (!request.signal.aborted) setError(err instanceof Error ? err.message : '成片解析失败，请重试')
    } finally {
      if (analysisRequest.current === request) {
        analysisRequest.current = null
        setAnalyzing(false)
      }
    }
  }

  const save = async (published: boolean) => {
    if (!editing || saving || analysisRequest.current) return
    const title = editing.title.trim()
    const category = editing.category.trim()
    const prompt = editing.prompt.trim()
    if (!title) {
      setError('请填写作品标题')
      return
    }
    if (published && (!category || !prompt || !editing.media.length)) {
      setError('发布前请填写分类、提示词并上传成片')
      return
    }
    setSaving(true)
    setError('')
    try {
      const detail = await saveDraft(editing, published)
      setEditing(normalizeDetail(detail))
      objectUrls.current.forEach((url) => URL.revokeObjectURL(url))
      objectUrls.current.clear()
      toast(published ? '作品已发布' : '草稿已保存', 'success')
      await load()
    } catch (err) {
      const message = err instanceof Error ? err.message : '保存失败'
      setError(message)
      toast(message, 'error')
    } finally {
      setSaving(false)
    }
  }

  const togglePublish = async () => {
    if (!statusTarget || saving) return
    const target = statusTarget
    setStatusTarget(null)
    setSaving(true)
    try {
      const detail = await api<Detail>(`/admin/inspirations/${target.id}`)
      if (detail.published === target.published) {
        await saveDraft(normalizeDetail(detail), !target.published)
      }
      toast(target.published ? '作品已下架' : '作品已发布', 'success')
      await load()
    } catch (err) {
      toast(err instanceof Error ? err.message : '状态更新失败，请重新加载后再试', 'error')
    } finally {
      setSaving(false)
    }
  }

  const openPolicy = () => {
    setPolicyDraft(uploadSettings ?? {
      enabled: false,
      title: '灵感作品上传协议',
      content: '',
    })
    setPolicyError('')
    setPolicyOpen(true)
  }

  const savePolicy = async () => {
    if (policyBusy) return
    if (!policyDraft.title.trim()) {
      setPolicyError('请填写上传协议标题')
      return
    }
    if (!policyDraft.content.trim()) {
      setPolicyError('请填写上传协议正文')
      return
    }
    setPolicyBusy(true)
    setPolicyError('')
    try {
      await put('/admin/settings', {
        settings: {
          'inspiration.upload.enabled': String(policyDraft.enabled),
          'inspiration.upload.title': policyDraft.title.trim(),
          'inspiration.upload.content': policyDraft.content.trim(),
        },
      })
      const next = { ...policyDraft, title: policyDraft.title.trim(), content: policyDraft.content.trim() }
      setUploadSettings(next)
      setPolicyOpen(false)
      toast(next.enabled ? '用户投稿已开启' : '用户投稿已关闭', 'success')
    } catch (err) {
      setPolicyError(err instanceof Error ? err.message : '协议保存失败')
    } finally {
      setPolicyBusy(false)
    }
  }

  const openReview = (item: Card, action: 'approve' | 'reject') => {
    setReviewTarget(item)
    setReviewAction(action)
    setReviewNote(action === 'reject' ? item.reviewNote || '' : '')
    setReviewError('')
  }

  const persistCategories = async (next: string[]): Promise<boolean> => {
    if (categoryBusy) return false
    setCategoryBusy(true)
    setCategoryError('')
    try {
      await put('/admin/settings', { settings: { 'inspiration.categories': JSON.stringify(next) } })
      setCategories(next)
      toast('灵感分类已更新', 'success')
      return true
    } catch (err) {
      setCategoryError(err instanceof Error ? err.message : '分类保存失败')
      return false
    } finally {
      setCategoryBusy(false)
    }
  }

  const addCategory = async () => {
    const name = categoryDraft.trim()
    if (!name) {
      setCategoryError('请输入分类名称')
      return
    }
    if (name.length > 48) {
      setCategoryError('分类名称最多 48 个字')
      return
    }
    if (categories.includes(name)) {
      setCategoryError('该分类已存在')
      return
    }
    if (await persistCategories([...categories, name])) {
      setCategoryDraft('')
    }
  }

  const submitReview = async () => {
    if (!reviewTarget || reviewBusy) return
    setReviewBusy(true)
    setReviewError('')
    try {
      await api<Detail>(`/admin/inspirations/${reviewTarget.id}/review`, {
        method: 'POST',
        body: JSON.stringify({ action: reviewAction, note: reviewNote.trim() }),
      })
      toast(reviewAction === 'approve' ? '作品已通过审核并发布' : '作品已驳回', 'success')
      setReviewTarget(null)
      await load()
    } catch (err) {
      setReviewError(err instanceof Error ? err.message : '审核失败')
    } finally {
      setReviewBusy(false)
    }
  }

  const workType = editing ? WORK_TYPES[editing.kind] : undefined
  const hasMedia = Boolean(editing?.media.length)
  const categoryOptions = Array.from(new Set([...categories, editing?.category.trim() || ''].filter(Boolean)))
  const hasVideo = hasMedia && editing?.kind === 'video'
  const editorBusy = saving || analyzing || confirmAnalysis

  return (
    <section className="view-section active">
      <div className="page-head">
        <div>
          <h1 className="page-title">灵感作品</h1>
          <p className="page-sub">发布成片与一套共用提示词，前台游客可浏览，登录后可带入创作台做同款。</p>
        </div>
        <button type="button" className="btn btn-primary" disabled={editorBusy || loadingEdit} onClick={openCreate}>
          <PlusIcon size={16} />
          新增作品
        </button>
      </div>

      <div className="aligned-card inspiration-policy-card">
        <div className="inspiration-policy-copy">
          <span className="badge badge-accent">用户投稿</span>
          <div>
            <strong>{uploadSettings?.title || '灵感作品上传协议'}</strong>
            <p>{uploadSettings
              ? uploadSettings.enabled
                ? '已开启：前台灵感页会显示「上传作品」入口，用户同意协议后可直接发布到灵感广场。'
                : '已关闭：前台不会显示上传入口，已有用户投稿仍可在这里编辑或下架。'
              : '正在读取投稿设置…'}</p>
          </div>
        </div>
        <button type="button" className="btn btn-outline btn-sm" onClick={openPolicy}>
          编辑协议
        </button>
      </div>

      <div className="aligned-card inspiration-category-card">
        <div className="inspiration-category-title">
          <span className="badge badge-accent">分类</span>
          <div>
            <strong>灵感分类</strong>
            <p>新建后可在新增或编辑作品时直接选择，已发布作品的分类会自动收录。</p>
          </div>
        </div>
        <div className="inspiration-category-chips">
          {categories.length ? categories.map((name) => (
            <span className="inspiration-category-chip" key={name}>
              {name}
              <button
                type="button"
                aria-label={`删除分类：${name}`}
                disabled={categoryBusy}
                onClick={() => void persistCategories(categories.filter((item) => item !== name))}
              >
                ×
              </button>
            </span>
          )) : <span className="help-text">还没有分类，先新建一个。</span>}
        </div>
        <div className="inspiration-category-form">
          <input
            className="input"
            maxLength={48}
            value={categoryDraft}
            placeholder="新分类名称，例如：户外服饰"
            onChange={(event) => setCategoryDraft(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault()
                addCategory()
              }
            }}
          />
          <button type="button" className="btn btn-outline btn-sm" disabled={categoryBusy} onClick={addCategory}>
            <PlusIcon size={15} />
            新建分类
          </button>
        </div>
        {categoryError ? <div className="inspiration-admin-feedback" role="alert">{categoryError}</div> : null}
      </div>

      {settingsError ? (
        <div className="inspiration-admin-feedback" role="alert">
          <span>{settingsError}</span>
          <button type="button" className="btn btn-outline btn-sm" onClick={() => void load()}>重试</button>
        </div>
      ) : null}

      {loading ? <div className="inspiration-admin-feedback" role="status">正在加载作品…</div> : listError ? (
        <div className="inspiration-admin-feedback" role="alert">
          <span>{listError}</span>
          <button type="button" className="btn btn-outline btn-sm" onClick={() => void load()}>重试</button>
        </div>
      ) : items.length ? (
        <div className="inspiration-admin-grid">
          {items.map((item) => (
            <article className="aligned-card inspiration-admin-card" key={item.id}>
              <div className="inspiration-admin-cover">
                {item.coverUrl ? (
                  <button
                    type="button"
                    className="inspiration-admin-cover-btn"
                    onClick={() => void openPreview(item)}
                    aria-label={item.kind === 'video' ? `播放视频：${item.title}` : `查看大图：${item.title}`}
                  >
                    {item.kind === 'video'
                      ? <video src={item.coverUrl} muted preload="metadata" />
                      : <img src={item.coverUrl} alt={item.title} loading="lazy" />}
                    {item.kind === 'video' ? (
                      <span className="inspiration-admin-play" aria-hidden="true">▶</span>
                    ) : null}
                  </button>
                ) : <span>暂无封面</span>}
                <span className={`badge ${item.published ? 'badge-success' : item.reviewStatus === 'rejected' ? 'badge-danger' : 'badge-warning'}`}>
                  {item.published ? '已发布' : item.reviewStatus === 'rejected' ? '未通过' : item.submitter ? '待审核' : '草稿'}
                </span>
              </div>
              <div className="inspiration-admin-copy">
                <span>{item.kind === 'image' ? `${item.mediaCount} 张图片` : WORK_TYPES[item.kind].label} · {item.category || '未分类'}</span>
                <h2>{item.title}</h2>
                {item.submitter ? (
                  <span className="inspiration-admin-submitter">
                    用户投稿 · {item.submitter.nickname || item.submittedName || item.submitter.phone}
                    {item.submittedAt ? ` · ${new Date(item.submittedAt).toLocaleString('zh-CN', { hour12: false })}` : ''}
                  </span>
                ) : null}
                {item.reviewNote && !item.published ? <p className="inspiration-admin-note">{item.reviewNote}</p> : null}
              </div>
              <div className="inspiration-admin-actions">
                <button type="button" className="btn btn-outline btn-sm" disabled={editorBusy || loadingEdit} onClick={() => void openEdit(item.id)}>编辑</button>
                {item.submitter ? (
                  <>
                    {item.reviewStatus !== 'approved' ? (
                      <button type="button" className="btn btn-primary btn-sm" disabled={editorBusy || loadingEdit || reviewBusy} onClick={() => openReview(item, 'approve')}>通过</button>
                    ) : null}
                    {item.reviewStatus !== 'rejected' ? (
                      <button type="button" className="btn btn-danger-outline btn-sm" disabled={editorBusy || loadingEdit || reviewBusy} onClick={() => openReview(item, 'reject')}>
                        {item.published ? '下架' : '驳回'}
                      </button>
                    ) : null}
                  </>
                ) : (
                  <button type="button" className={`btn btn-sm ${item.published ? 'btn-danger-outline' : 'btn-primary'}`} disabled={editorBusy || loadingEdit} onClick={() => setStatusTarget(item)}>
                    {item.published ? '下架' : '发布'}
                  </button>
                )}
              </div>
            </article>
          ))}
        </div>
      ) : (
        <Empty>
          暂无灵感作品。新增作品并发布后会显示在前台灵感页。
        </Empty>
      )}

      <Modal
        open={Boolean(editing) || loadingEdit}
        title={loadingEdit ? '正在加载作品' : editing?.id ? `编辑作品 #${editing.id}` : '新增灵感作品'}
        wide
        busy={analyzing}
        closeDisabled={saving || confirmAnalysis}
        onClose={closeEdit}
        footer={editing ? (
          <>
            <button type="button" className="btn btn-outline" disabled={editorBusy} onClick={closeEdit}>取消</button>
            {!editing.published ? (
              <button type="button" className="btn btn-outline" disabled={editorBusy} onClick={() => void save(false)}>
                {saving ? '保存中…' : '保存草稿'}
              </button>
            ) : null}
            <button type="button" className="btn btn-primary" disabled={editorBusy} onClick={() => void save(true)}>
              {saving ? '上传并保存…' : editing.published ? '保存并更新' : '发布作品'}
            </button>
          </>
        ) : null}
      >
        {loadingEdit || !editing || !workType ? <div className="help-text">正在读取作品内容…</div> : (
          <fieldset className="inspiration-editor" disabled={editorBusy}>
            {error ? <div className="inspiration-editor-error" role="alert">{error}</div> : null}
            <div className="grid-2">
              <label className="field">
                <span className="field-label">作品标题</span>
                <input className="input" maxLength={120} value={editing.title} onChange={(event) => setEditing({ ...editing, title: event.target.value })} placeholder="例如：雪山露营冲锋衣组图" />
              </label>
              <div className="field">
                <label className="field-label" htmlFor="inspiration-category">分类</label>
                <Select id="inspiration-category" value={editing.category} disabled={editorBusy}
                  onChange={(event) => setEditing({ ...editing, category: event.target.value })}>
                  <option value="">未分类</option>
                  {categoryOptions.map((name) => <option key={name} value={name}>{name}</option>)}
                </Select>
              </div>
            </div>
            <div className="grid-2">
              <div className="field">
                <label className="field-label" id="inspiration-kind-label" htmlFor="inspiration-kind">作品类型</label>
                <Select id="inspiration-kind" aria-labelledby="inspiration-kind-label" value={editing.kind} disabled={editorBusy} onChange={(event) => changeKind(event.target.value as WorkKind)}>
                  <option value="single_image" disabled={hasVideo || editing.media.length > 1}>{WORK_TYPES.single_image.label}</option>
                  <option value="image" disabled={hasVideo}>{WORK_TYPES.image.label}</option>
                  <option value="video" disabled={hasMedia && !hasVideo}>{WORK_TYPES.video.label}</option>
                </Select>
                {hasMedia ? <span className="help-text">{editing.media.length > 1 ? '保留一张图片即可切换为单图。' : '更换图片或视频类型前，请先移除当前成片。'}</span> : null}
              </div>
              <div className="field">
                <span className="field-label">发布状态</span>
                <div className="inspiration-status-line">{editing.published ? '已发布' : '草稿'}</div>
              </div>
            </div>
            <label className="field">
              <span className="field-label">
                <span>{editing.kind === 'video' ? '分镜脚本（做同款提示词）' : '共用提示词'}</span>
                <span className="help-text tabular">{editing.prompt.length} / 4000</span>
              </span>
              <textarea
                className="textarea"
                rows={5}
                maxLength={4000}
                value={editing.prompt}
                onChange={(event) => setEditing({ ...editing, prompt: event.target.value })}
                placeholder={editing.kind === 'video' ? '一键解析可生成带时间段的分镜脚本，也可以手动填写。' : '所有图片共用。做同款时只带入这段提示词，不上传成片素材。'}
              />
            </label>

            <div className="inspiration-upload-head">
              <div>
                <strong>成片与封面</strong>
                <p>{workType.hint}</p>
              </div>
              <div className="inspiration-upload-actions">
                <button type="button" className="btn btn-outline btn-sm" disabled={editing.media.length >= workType.limit} onClick={() => fileInput.current?.click()}>
                  <PlusIcon size={15} />
                  添加{editing.kind === 'video' ? '视频' : '图片'}
                </button>
                <button
                  type="button"
                  className="btn btn-outline btn-sm"
                  disabled={!hasMedia || editorBusy}
                  onClick={() => {
                    if (analysisRequest.current) return
                    if (editing.title.trim() || editing.prompt.trim()) setConfirmAnalysis(true)
                    else void analyzeMedia()
                  }}
                >
                  <CpuIcon size={15} />
                  {analyzing ? '解析中…' : '一键解析'}
                </button>
              </div>
              <input
                ref={fileInput}
                type="file"
                hidden
                accept={editing.kind === 'video' ? '.mp4,.webm' : '.jpg,.jpeg,.png,.webp,.gif'}
                multiple={editing.kind === 'image'}
                onChange={(event) => addFiles(event.target.files)}
              />
            </div>
            {analyzing ? (
              <p className="help-text" role="status">
                {editing.kind === 'video' ? '正在识别镜头、抽取画面并生成分镜脚本，请保持此窗口打开…' : '正在解析成片并生成标题和提示词…'}
              </p>
            ) : null}

            {editing.media.length ? (
              <div className="inspiration-media-editor">
                {editing.media.map((item, index) => (
                  <div className={`inspiration-media-item ${editing.coverIndex === index ? 'is-cover' : ''}`} key={`${item.key}-${item.preview}`}>
                    {editing.kind === 'video' ? (
                      <div className="inspiration-media-preview is-video">
                        <video src={item.preview} controls playsInline preload="metadata" />
                      </div>
                    ) : (
                      <button type="button" className="inspiration-media-preview" disabled={editing.media.length === 1} onClick={() => setEditing({ ...editing, coverIndex: index })} aria-label={`设置 ${item.name} 为封面`} aria-pressed={editing.coverIndex === index}>
                        <img src={item.preview} alt={item.name} />
                      </button>
                    )}
                    <span className="inspiration-media-name" title={item.name}>{item.name}</span>
                    <div className="inspiration-media-tools">
                      {editing.media.length > 1 ? (
                        <>
                          <button type="button" className="text-button" disabled={index === 0} onClick={() => moveMedia(index, -1)} aria-label={`向前移动 ${item.name}`}>←</button>
                          <button type="button" className="text-button" disabled={index === editing.media.length - 1} onClick={() => moveMedia(index, 1)} aria-label={`向后移动 ${item.name}`}>→</button>
                        </>
                      ) : null}
                      <button type="button" className="text-button danger" onClick={() => removeMedia(index)} aria-label={`移除 ${item.name}`}>移除</button>
                    </div>
                    {editing.coverIndex === index ? <span className="inspiration-cover-tag">封面</span> : null}
                  </div>
                ))}
              </div>
            ) : (
              <div className="inspiration-upload-empty">
                <strong>尚未添加成片</strong>
                <span>{editing.kind === 'image' ? '上传图片后，可在缩略图中选择封面。' : '上传的成片将自动用作封面。'}</span>
              </div>
            )}
            {editing.media.length > 1 ? <p className="help-text">点击缩略图选择封面，用箭头调整展示顺序。</p> : null}
          </fieldset>
        )}
      </Modal>

      <Confirm
        open={confirmAnalysis}
        title={editing?.kind === 'video' ? '重新生成标题和分镜脚本' : '重新生成标题和提示词'}
        description={editing?.kind === 'video' ? '解析成功后将替换当前填写的标题和分镜脚本。' : '解析成功后将替换当前填写的标题和提示词。'}
        confirmText="开始解析"
        danger={false}
        onCancel={() => setConfirmAnalysis(false)}
        onConfirm={() => void analyzeMedia()}
      />

      <Confirm
        open={Boolean(statusTarget)}
        title={statusTarget?.published ? '确认下架' : '确认发布'}
        confirmText={statusTarget?.published ? '确认下架' : '确认发布'}
        danger={Boolean(statusTarget?.published)}
        description={statusTarget?.published
          ? `「${statusTarget?.title}」下架后，前台将无法继续浏览或做同款。`
          : `「${statusTarget?.title}」发布后会立即出现在前台灵感页。`}
        onCancel={() => setStatusTarget(null)}
        onConfirm={() => void togglePublish()}
      />

      <Modal
        open={policyOpen}
        title="用户投稿与上传协议"
        wide
        busy={policyBusy}
        closeDisabled={policyBusy}
        onClose={() => setPolicyOpen(false)}
        footer={(
          <>
            <button type="button" className="btn btn-outline" disabled={policyBusy} onClick={() => setPolicyOpen(false)}>取消</button>
            <button type="button" className="btn btn-primary" disabled={policyBusy} onClick={() => void savePolicy()}>
              {policyBusy ? '保存中…' : '保存配置'}
            </button>
          </>
        )}
      >
        <fieldset className="inspiration-editor" disabled={policyBusy}>
          {policyError ? <div className="inspiration-editor-error" role="alert">{policyError}</div> : null}
          <div className="switch-row">
            <div>
              <strong>允许用户上传灵感作品</strong>
              <div className="help-text">开启后，前台灵感页会显示「上传作品」入口。</div>
            </div>
            <button
              type="button"
              className={`toggle-pill ${policyDraft.enabled ? 'on' : ''}`}
              onClick={() => setPolicyDraft((current) => ({ ...current, enabled: !current.enabled }))}
              aria-label="切换用户上传入口"
              aria-pressed={policyDraft.enabled}
            />
          </div>
          <label className="field">
            <span className="field-label">协议标题</span>
            <input className="input" maxLength={120} value={policyDraft.title}
              onChange={(event) => setPolicyDraft((current) => ({ ...current, title: event.target.value }))}
              placeholder="例如：灵感作品上传协议" />
          </label>
          <label className="field">
            <span className="field-label">
              <span>协议正文</span>
              <span className="help-text tabular">{policyDraft.content.length} / 8000</span>
            </span>
            <textarea
              className="textarea"
              rows={12}
              maxLength={8000}
              value={policyDraft.content}
              onChange={(event) => setPolicyDraft((current) => ({ ...current, content: event.target.value }))}
              placeholder="填写用户上传作品前需要阅读并同意的协议内容。"
            />
          </label>
          <p className="help-text">
            协议内容修改后版本会自动更新，用户需要重新阅读并同意最新版本才能提交作品。
          </p>
        </fieldset>
      </Modal>

      <Modal
        open={Boolean(reviewTarget)}
        title={reviewAction === 'approve' ? '通过投稿并发布' : reviewTarget?.published ? '下架用户投稿' : '驳回用户投稿'}
        busy={reviewBusy}
        closeDisabled={reviewBusy}
        onClose={() => setReviewTarget(null)}
        footer={(
          <>
            <button type="button" className="btn btn-outline" disabled={reviewBusy} onClick={() => setReviewTarget(null)}>取消</button>
            <button
              type="button"
              className={`btn ${reviewAction === 'reject' ? 'btn-danger-outline' : 'btn-primary'}`}
              disabled={reviewBusy}
              onClick={() => void submitReview()}
            >
              {reviewBusy ? '处理中…' : reviewAction === 'approve' ? '通过并发布' : reviewTarget?.published ? '确认下架' : '确认驳回'}
            </button>
          </>
        )}
      >
        <div className="inspiration-editor">
          {reviewError ? <div className="inspiration-editor-error" role="alert">{reviewError}</div> : null}
          {reviewTarget?.coverUrl ? (
            <div className="inspiration-review-media">
              {reviewTarget.kind === 'video'
                ? <video key={reviewTarget.coverUrl} src={reviewTarget.coverUrl} controls playsInline preload="metadata" />
                : <img src={reviewTarget.coverUrl} alt={reviewTarget.title} />}
            </div>
          ) : null}
          <p className="help-text" style={{ margin: 0 }}>
            {reviewAction === 'approve'
              ? `「${reviewTarget?.title || ''}」通过后会立即展示在前台灵感页。`
              : `「${reviewTarget?.title || ''}」将不会展示在前台，可填写原因供投稿用户查看。`}
          </p>
          <label className="field">
            <span className="field-label">{reviewAction === 'approve' ? '审核备注（选填）' : '驳回原因（选填）'}</span>
            <textarea
              className="textarea"
              rows={4}
              maxLength={255}
              value={reviewNote}
              onChange={(event) => setReviewNote(event.target.value)}
              placeholder={reviewAction === 'approve' ? '例如：画面清晰，主题符合灵感广场定位。' : '例如：图片含他人品牌标识，请替换后重新提交。'}
            />
          </label>
        </div>
      </Modal>

      <Modal
        open={Boolean(previewCard)}
        title={previewCard ? `${previewCard.kind === 'video' ? '视频预览' : '作品预览'} · ${previewCard.title}` : '作品预览'}
        wide
        onClose={closePreview}
        footer={previewCard ? (
          <>
            <button type="button" className="btn btn-outline" onClick={closePreview}>关闭</button>
            <button
              type="button"
              className="btn btn-outline"
              disabled={editorBusy || loadingEdit}
              onClick={() => {
                const targetId = previewCard.id
                closePreview()
                void openEdit(targetId)
              }}
            >
              编辑
            </button>
            {previewCard.submitter && previewCard.reviewStatus !== 'rejected' ? (
              <button
                type="button"
                className="btn btn-danger-outline"
                disabled={reviewBusy}
                onClick={() => {
                  const target = previewCard
                  closePreview()
                  openReview(target, 'reject')
                }}
              >
                {previewCard.published ? '下架' : '驳回'}
              </button>
            ) : null}
            {previewCard.submitter && previewCard.reviewStatus !== 'approved' ? (
              <button
                type="button"
                className="btn btn-primary"
                disabled={reviewBusy}
                onClick={() => {
                  const target = previewCard
                  closePreview()
                  openReview(target, 'approve')
                }}
              >
                通过
              </button>
            ) : null}
          </>
        ) : null}
      >
        {previewCard ? (() => {
          const activeMedia = previewDetail?.media[previewIndex]?.url || previewCard.coverUrl
          return (
            <div className="inspiration-preview-body">
              <div className="inspiration-preview-stage">
                {activeMedia ? previewCard.kind === 'video' ? (
                  <video key={activeMedia} src={activeMedia} controls autoPlay playsInline preload="metadata" />
                ) : (
                  <img src={activeMedia} alt={previewCard.title} />
                ) : <span className="help-text">暂无媒体文件</span>}
              </div>
              {previewDetail && previewDetail.media.length > 1 ? (
                <div className="inspiration-preview-thumbs">
                  {previewDetail.media.map((media, idx) => (
                    <button
                      type="button"
                      key={media.id || idx}
                      className={`inspiration-preview-thumb ${idx === previewIndex ? 'active' : ''}`}
                      onClick={() => setPreviewIndex(idx)}
                      aria-label={`查看第 ${idx + 1} 张图片`}
                    >
                      <img src={media.url} alt={media.name} />
                    </button>
                  ))}
                </div>
              ) : null}
              <div className="inspiration-preview-meta">
                <span>类型：{previewCard.kind === 'image' ? `${previewCard.mediaCount} 张图片` : WORK_TYPES[previewCard.kind].label}</span>
                <span>分类：{previewCard.category || '未分类'}</span>
                {previewCard.submitter ? (
                  <span>投稿人：{previewCard.submitter.nickname || previewCard.submittedName || previewCard.submitter.phone}</span>
                ) : null}
              </div>
              {previewLoading ? (
                <p className="help-text" style={{ margin: 0 }}>正在加载提示词与完整信息…</p>
              ) : previewDetail?.prompt ? (
                <div className="inspiration-preview-prompt">
                  <strong>{previewCard.kind === 'video' ? '分镜脚本（提示词）' : '共用提示词'}</strong>
                  <p>{previewDetail.prompt}</p>
                </div>
              ) : null}
            </div>
          )
        })() : null}
      </Modal>
    </section>
  )
}
