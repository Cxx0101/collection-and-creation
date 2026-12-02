import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api'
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
}

type Media = { id: string; name: string; url: string }
type Detail = Card & { prompt: string; media: Media[]; coverIndex: number; revision: number }
type DraftItem = { key: string; name: string; preview: string; file?: File }
type Analysis = { title: string; prompt: string }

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
  const fileInput = useRef<HTMLInputElement>(null)
  const editRequest = useRef<AbortController | null>(null)
  const analysisRequest = useRef<AbortController | null>(null)
  const objectUrls = useRef<Set<string>>(new Set())

  const load = useCallback(async () => {
    setLoading(true)
    setListError('')
    try {
      setItems(await api<Card[]>('/admin/inspirations'))
    } catch (err) {
      setListError(err instanceof Error ? err.message : '灵感作品加载失败')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => () => {
    editRequest.current?.abort()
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

  const workType = editing ? WORK_TYPES[editing.kind] : undefined
  const hasMedia = Boolean(editing?.media.length)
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
                {item.coverUrl ? item.kind === 'video'
                  ? <video src={item.coverUrl} muted preload="metadata" />
                  : <img src={item.coverUrl} alt={item.title} loading="lazy" />
                  : <span>暂无封面</span>}
                <span className={`badge ${item.published ? 'badge-success' : 'badge-warning'}`}>
                  {item.published ? '已发布' : '草稿'}
                </span>
              </div>
              <div className="inspiration-admin-copy">
                <span>{item.kind === 'image' ? `${item.mediaCount} 张图片` : WORK_TYPES[item.kind].label} · {item.category || '未分类'}</span>
                <h2>{item.title}</h2>
              </div>
              <div className="inspiration-admin-actions">
                <button type="button" className="btn btn-outline btn-sm" disabled={editorBusy || loadingEdit} onClick={() => void openEdit(item.id)}>编辑</button>
                <button type="button" className={`btn btn-sm ${item.published ? 'btn-danger-outline' : 'btn-primary'}`} disabled={editorBusy || loadingEdit} onClick={() => setStatusTarget(item)}>
                  {item.published ? '下架' : '发布'}
                </button>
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
              <label className="field">
                <span className="field-label">分类</span>
                <input className="input" maxLength={48} value={editing.category} onChange={(event) => setEditing({ ...editing, category: event.target.value })} placeholder="例如：户外服饰" />
              </label>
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
                className="input"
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
                    <button type="button" className="inspiration-media-preview" disabled={editing.media.length === 1} onClick={() => setEditing({ ...editing, coverIndex: index })} aria-label={`设置 ${item.name} 为封面`} aria-pressed={editing.coverIndex === index}>
                      {editing.kind === 'video'
                        ? <video src={item.preview} muted preload="metadata" />
                        : <img src={item.preview} alt={item.name} />}
                    </button>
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
    </section>
  )
}
