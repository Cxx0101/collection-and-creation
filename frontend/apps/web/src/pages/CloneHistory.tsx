import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, Navigate, NavLink, useParams } from 'react-router-dom'
import { ApiError, api, del, post } from '../api'
import { useApp } from '../AppContext'
import { ConfirmModal, EmptyState, Modal } from '../components'
import type { Asset, Product, StudioJob } from '../types'

export type CloneMode = 'video' | 'photo'

type CloneRecord = { job: StudioJob; assets: Asset[] | null; sourceImages?: string[] | null }
type RecordsPage = { items: CloneRecord[]; page: number; pageSize: number; total: number }

const modeLabels = { photo: '图文复刻', video: '视频复刻' }
export const PLATFORM_LABELS: Record<string, string> = { douyin: '抖音', xiaohongshu: '小红书', tiktok: 'TikTok', general: '通用图文' }
const activeStatuses = new Set(['queued', 'running', 'waiting_for_user'])
const terminalStatuses = new Set(['succeeded', 'failed', 'cancelled'])
const statusLabels: Record<string, string> = {
  queued: '排队中', running: '生成中', waiting_for_user: '待确认', succeeded: '已完成', failed: '失败', cancelled: '已取消',
}

function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {}
}

export function parseJobParams(value: string) {
  try {
    return asRecord(JSON.parse(value))
  } catch {
    return {}
  }
}

function asText(value: unknown) {
  return typeof value === 'string' ? value.trim() : ''
}

function textList(value: unknown) {
  return Array.isArray(value) ? [...new Set(value.map(asText).filter(Boolean))] : []
}

function sourceLink(value: unknown) {
  try {
    const url = new URL(asText(value))
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : ''
  } catch {
    return ''
  }
}

function RecordFields({ fields }: { fields: [string, ReactNode][] }) {
  return (
    <dl className="clone-record-fields">
      {fields.filter(([, value]) => value).map(([label, value]) => (
        <div key={label}><dt>{label}</dt><dd>{value}</dd></div>
      ))}
    </dl>
  )
}

type RecordImage = { url: string; alt: string }

function RecordImageStrip({ images, label }: { images: RecordImage[]; label: string }) {
  const [activeIndex, setActiveIndex] = useState<number | null>(null)

  useEffect(() => {
    if (activeIndex === null) return
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'ArrowLeft') {
        event.preventDefault()
        setActiveIndex((current) => current === null ? null : (current - 1 + images.length) % images.length)
      }
      if (event.key === 'ArrowRight') {
        event.preventDefault()
        setActiveIndex((current) => current === null ? null : (current + 1) % images.length)
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [activeIndex, images.length])

  useEffect(() => {
    if (activeIndex !== null && activeIndex >= images.length) setActiveIndex(null)
  }, [activeIndex, images.length])

  if (!images.length) return null
  const active = activeIndex === null ? null : images[activeIndex]
  const step = (direction: -1 | 1) => {
    setActiveIndex((current) => current === null ? null : (current + direction + images.length) % images.length)
  }

  return (
    <>
      <div className="clone-record-images">
        {images.map((image, index) => (
          <button
            key={`${image.url}-${index}`}
            type="button"
            className="clone-record-image-button"
            onClick={() => setActiveIndex(index)}
            aria-label={`查看${label}第 ${index + 1} 张大图`}
          >
            <img src={image.url} alt={image.alt} loading="lazy" decoding="async" />
            <span aria-hidden="true">查看大图</span>
          </button>
        ))}
      </div>
      <Modal
        open={active !== null}
        title={activeIndex === null ? label : `${label} · ${activeIndex + 1} / ${images.length}`}
        onClose={() => setActiveIndex(null)}
        wide
        className="clone-image-carousel-modal"
        footer={
          <>
            <span className="help-text">可用键盘方向键浏览</span>
            <div className="clone-image-carousel-footer-actions">
              <button type="button" className="btn btn-outline" onClick={() => step(-1)}>上一张</button>
              <button type="button" className="btn btn-outline" onClick={() => step(1)}>下一张</button>
            </div>
          </>
        }
      >
        {active ? (
          <div className="clone-image-carousel">
            <div className="clone-image-carousel-stage">
              <img src={active.url} alt={active.alt} />
              {images.length > 1 ? (
                <>
                  <button type="button" className="clone-image-carousel-arrow prev" onClick={() => step(-1)} aria-label="上一张图片">‹</button>
                  <button type="button" className="clone-image-carousel-arrow next" onClick={() => step(1)} aria-label="下一张图片">›</button>
                </>
              ) : null}
            </div>
            {images.length > 1 ? (
              <div className="clone-image-carousel-thumbs" aria-label="图片列表">
                {images.map((image, index) => (
                  <button
                    key={`${image.url}-thumb-${index}`}
                    type="button"
                    className={index === activeIndex ? 'is-active' : ''}
                    onClick={() => setActiveIndex(index)}
                    aria-label={`查看第 ${index + 1} 张图片`}
                    aria-current={index === activeIndex ? 'true' : undefined}
                  >
                    <img src={image.url} alt="" loading="lazy" decoding="async" />
                  </button>
                ))}
              </div>
            ) : null}
          </div>
        ) : null}
      </Modal>
    </>
  )
}

function RecordPlan({ params, assets, mode, open, sourceImages }: {
  params: Record<string, unknown>
  assets: Asset[]
  mode: CloneMode
  open: boolean
  sourceImages: string[]
}) {
  const scenes = Array.isArray(params.scenes) ? params.scenes.map(asRecord) : []
  const strategy = asRecord(params.photoStrategy)
  const cover = asRecord(strategy.cover)
  const finalCopy = asRecord(params.photoCopy)
  const motionPlan = asRecord(params.motionPlan)
  const detailedTitles = Array.isArray(finalCopy.titleVariants) ? finalCopy.titleVariants.map(asRecord) : []
  const pending = [...new Set([...textList(strategy.pendingItems), ...textList(finalCopy.pendingItems)])]
  const captionTitle = asText(params.captionTitle)
  const captionBody = asText(params.captionBody)
  const titleVariants = textList(params.titleVariants).filter((title) => title !== captionTitle)
  const tags = textList(params.tags).map((tag) => '#' + tag.replace(/^#+/, ''))
  const keywords = textList(params.keywords)
  const summary = asText(params.summary)
  const interaction = asText(params.interaction)
  const isPhoto = mode === 'photo'
  const images = assets.filter((asset) => asset.kind === 'image' && asset.url)
  const video = assets.find((asset) => asset.kind === 'video' && asset.url)
  const sourceTitle = asText(params.sourceTitle)
  const sourceText = asText(params.sourceText)
  const modelNote = asText(params.modelNote)
  if (!scenes.length && !captionTitle && !captionBody && !images.length && !video && !summary) return null
  return (
    <details className="clone-record-plan" open={open || undefined}>
      <summary>
        {isPhoto ? (images.length ? `查看图文复刻方案（${images.length} 张）` : '查看图文复刻方案') : '查看视频成片与分镜'}
      </summary>
      <div className="clone-record-plan-body">
        {sourceImages.length || sourceTitle || sourceText ? (
          <section className="clone-record-source">
            <h4>原帖素材（复刻依据）</h4>
            {sourceTitle ? <strong>{sourceTitle}</strong> : null}
            {sourceText ? <p className="help-text">{sourceText}</p> : null}
            {sourceImages.length ? (
              <RecordImageStrip
                label="原帖图片"
                images={sourceImages.map((url, index) => ({ url, alt: `原帖第 ${index + 1} 张图片` }))}
              />
            ) : (
              <p className="clone-record-warning">这条记录没有原帖图片，方案不是按原帖画面复刻的，请重新采集原帖后再复刻。</p>
            )}
            {modelNote ? <p className="help-text">{modelNote}</p> : null}
          </section>
        ) : null}
        {isPhoto && (images.length > 0 || scenes.length > 0) ? <h4>图片复刻方案</h4> : null}
        {isPhoto && asText(cover.layout) ? <RecordFields fields={[
          ['封面短标题', asText(finalCopy.coverHeadline) || asText(cover.headline)],
          ['封面副标题', asText(cover.subhead)],
          ['封面布局', asText(cover.layout)],
          ['原帖钩子', asText(strategy.hook)],
          ['行文结构', asText(strategy.storyStructure)],
          ['情绪与视觉机制', [asText(strategy.emotion), asText(strategy.visualMechanism)].filter(Boolean).join(' · ')],
        ]} /> : null}
        {images.length > 0 && isPhoto ? (
          <RecordImageStrip
            label="复刻图片"
            images={images.map((image, index) => ({
              url: image.url,
              alt: index === 0 ? '复刻封面' : `第 ${index + 1} 张复刻图片`,
            }))}
          />
        ) : null}
        {!isPhoto && video ? (
          <div className="clone-record-video">
            <video controls playsInline preload="none" src={video.url} aria-label="复刻视频成片" />
            <a className="text-button" href={video.url} target="_blank" rel="noopener noreferrer">打开视频 ↗</a>
          </div>
        ) : null}
        {!isPhoto && asText(motionPlan.route) ? <RecordFields fields={[
          ['生成方式', motionPlan.route === 'reshoot' ? '实拍镜头重拍 · 分镜脚本与商品图' : '全能参考 · 原片动作、分镜脚本与商品图'],
          ['参考片段', motionPlan.route !== 'reshoot' && typeof motionPlan.referenceEnd === 'number' ? `原片开头 ${motionPlan.referenceEnd.toFixed(2)} 秒` : ''],
          ['实际成片时长', typeof params.detectedOutputDuration === 'number' ? `${params.detectedOutputDuration.toFixed(2)} 秒` : ''],
        ]} /> : null}
        {scenes.map((scene, index) => {
          const label = isPhoto ? (index === 0 ? '封面' : `第 ${index + 1} 页`) : `镜头 ${index + 1}`
          const description = asText(scene.description)
          const prompt = asText(scene.prompt)
          return (
            <details className="clone-record-scene" key={index}>
              <summary>{[label, !isPhoto && asText(scene.time), asText(scene.title)].filter(Boolean).join(' · ')}</summary>
              <RecordFields fields={[
                [isPhoto ? '画面描述' : '原片结构与动作', description],
                ['原片可见文字', !isPhoto && asText(scene.onscreenText)],
                ['构图与场景', asText(scene.layout)],
                ['实拍布景', asText(scene.shootingSetup)],
                ['光影色调', asText(scene.lighting)],
                ['文字排版', asText(scene.textLayout)],
                ['英文关键词', asText(scene.aiKeywords)],
                ['机位与运镜', asText(scene.camera)],
                ['口播', !isPhoto && asText(scene.voice)],
                [isPhoto ? '生成提示词' : '确认的画面要求', prompt !== description && prompt],
              ]} />
            </details>
          )
        })}
        {summary ? <RecordFields fields={[[isPhoto ? '视觉策略' : '叙事节奏', summary]]} /> : null}
        {isPhoto && (captionTitle || titleVariants.length > 0 || detailedTitles.length > 0) ? (
          <section className="clone-record-copy">
            <h4>标题复刻方案</h4>
            {detailedTitles.length ? (
              <ol>
                {detailedTitles.map((entry) => (
                  <li key={asText(entry.title)}>
                    <strong>{asText(entry.title)}</strong>
                    <p className="help-text">{[({ scene: '场景', pain: '痛点', tips: '干货', contrast: '反差', emotion: '共鸣', benefit: '卖点' } as Record<string, string>)[asText(entry.angle)],
                      asText(entry.hookWord), asText(entry.mechanism)].filter(Boolean).join(' · ')}</p>
                  </li>
                ))}
              </ol>
            ) : (
              <>
                {captionTitle ? <strong>{captionTitle}</strong> : null}
                {titleVariants.length ? <ul>{titleVariants.map((title) => <li key={title}>{title}</li>)}</ul> : null}
              </>
            )}
          </section>
        ) : null}
        {isPhoto && (captionBody || keywords.length > 0 || tags.length > 0 || interaction) ? (
          <section className="clone-record-copy">
            <h4>正文内容复刻方案</h4>
            {captionBody ? <p>{captionBody}</p> : null}
            <RecordFields fields={[
              ['关键词', keywords.join(' · ')], ['话题', tags.join('  ')], ['互动建议', interaction],
              ['正文机制', asText(finalCopy.captionMechanism)],
            ]} />
          </section>
        ) : null}
        {pending.length ? (
          <section className="clone-record-copy">
            <h4>待确认与补充要素</h4>
            <ul>{pending.map((item) => <li key={item}>{item}</li>)}</ul>
          </section>
        ) : null}
      </div>
    </details>
  )
}

export default function CloneHistoryPage() {
  const { mode } = useParams()
  const { toast } = useApp()
  const [products, setProducts] = useState<Product[]>([])

  useEffect(() => {
    const controller = new AbortController()
    void api<Product[]>('/products', { signal: controller.signal })
      .then(setProducts)
      .catch((error) => {
        if (controller.signal.aborted) return
        toast(error instanceof Error ? error.message : '商品资料加载失败，记录中的商品名称可能不完整', 'error')
      })
    return () => controller.abort()
  }, [toast])

  if (mode !== 'photo' && mode !== 'video') return <Navigate to="/clone/history/video" replace />
  return <CloneHistory key={mode} mode={mode} products={products} />
}

function CloneHistory({ mode, products }: {
  mode: CloneMode
  products: Product[]
}) {
  const { toast } = useApp()
  const [data, setData] = useState<RecordsPage | null>(null)
  const [error, setError] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<{ id: number; title: string } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [captionRetryId, setCaptionRetryId] = useState<number | null>(null)
  const requestSequence = useRef(0)
  const label = modeLabels[mode]
  const page = data?.page ?? 1
  const pages = Math.max(1, Math.ceil((data?.total ?? 0) / (data?.pageSize ?? 10)))
  const isPhoto = mode === 'photo'

  const load = useCallback(async (targetPage: number, silent = false) => {
    const sequence = ++requestSequence.current
    if (!silent) setRefreshing(true)
    try {
      const next = await api<RecordsPage>(`/clone/records?mode=${mode}&page=${targetPage}`)
      if (sequence !== requestSequence.current) return
      setData(next)
      setError('')
    } catch (reason) {
      if (sequence === requestSequence.current) {
        setError(reason instanceof Error ? reason.message : '读取复刻记录失败')
      }
    } finally {
      if (sequence === requestSequence.current) setRefreshing(false)
    }
  }, [mode])

  useEffect(() => {
    void load(1)
    return () => { requestSequence.current += 1 }
  }, [load])

  const hasActiveJobs = data?.items.some(({ job }) => activeStatuses.has(job.status)) ?? false
  useEffect(() => {
    if (!hasActiveJobs || refreshing || deleting) return
    let stopped = false
    let timer = 0
    const poll = () => {
      timer = window.setTimeout(async () => {
        if (stopped) return
        if (document.visibilityState === 'visible') {
          await load(page, true)
        }
        if (!stopped) poll()
      }, 5000)
    }
    const onVisibility = () => {
      if (document.visibilityState === 'visible' && !stopped) {
        window.clearTimeout(timer)
        void load(page, true).finally(() => {
          if (!stopped) poll()
        })
      }
    }
    poll()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      stopped = true
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [deleting, hasActiveJobs, load, page, refreshing])

  const remove = async () => {
    if (!deleteTarget || deleting) return
    setDeleting(true)
    try {
      try {
        await del(`/studio/jobs/${deleteTarget.id}`)
      } catch (reason) {
        if (!(reason instanceof ApiError && reason.status === 404)) throw reason
      }
      setDeleteTarget(null)
      setData((current) => current && {
        ...current,
        total: Math.max(0, current.total - 1),
        items: current.items.filter(({ job }) => job.id !== deleteTarget.id),
      })
      await load(page)
    } catch (reason) {
      toast(reason instanceof Error ? reason.message : '删除复刻记录失败', 'error')
    } finally {
      setDeleting(false)
    }
  }

  const retryCaption = async (jobId: number, revision: number) => {
    if (captionRetryId !== null) return
    setCaptionRetryId(jobId)
    try {
      await post(`/clone/records/${jobId}/retry-caption`, { revision })
      toast('文案重写已加入任务', 'success')
      await load(page)
    } catch (reason) {
      toast(reason instanceof Error ? reason.message : '提交文案重写失败', 'error')
    } finally {
      setCaptionRetryId(null)
    }
  }

  return (
    <section className="view-section active clone-history" aria-labelledby="clone-history-title">
      <header className="page-head clone-history-heading">
        <div>
          <h1 id="clone-history-title" className="page-title">{label}记录</h1>
          <p className="page-sub">进行中的任务会自动刷新。</p>
        </div>
        <div className="page-actions">
          <nav className="tabs-bar" aria-label="复刻记录类型">
            <NavLink to="/clone/history/video" className="tab-btn">视频复刻记录</NavLink>
            <NavLink to="/clone/history/photo" className="tab-btn">图文复刻记录</NavLink>
          </nav>
          <button type="button" className="btn btn-outline" disabled={refreshing || deleting} onClick={() => void load(page)}>
            {refreshing ? '刷新中…' : '刷新记录'}
          </button>
          <Link to="/clone" className="btn btn-outline">返回工作台</Link>
        </div>
      </header>
      {error ? <p className="clone-record-error" role="alert">{error}</p> : null}
      {!data && !error ? <EmptyState>正在读取{label}记录…</EmptyState> : null}
      {data && !data.items.length ? <EmptyState>暂无{label}记录。提交生成后，可在这里查看任务和结果。</EmptyState> : null}
      {data?.items.map(({ job, assets, sourceImages }) => {
        const params = parseJobParams(job.params)
        const media = (assets ?? []).filter((asset) => asset.kind === (isPhoto ? 'image' : 'video') && asset.url)
        const sourceImageUrls = (sourceImages ?? []).filter(Boolean)
        const missingSource = isPhoto && Boolean(sourceLink(params.sourceUrl)) && sourceImageUrls.length === 0
        const title = (isPhoto && asText(params.captionTitle)) || asText(params.title) || job.prompt.trim().slice(0, 80) || `${label} #${job.id}`
        const product = asText(params.productName) || products.find((item) => item.id === params.productId)?.name ||
          (params.productId ? '已绑定商品' : '未绑定商品')
        const platform = asText(params.platform)
        const captionLength = Array.from(asText(params.captionBody).replace(/\s/gu, '')).length
        const captionWarning = isPhoto && job.status === 'succeeded' && platform === 'xiaohongshu' &&
          captionLength > 0 && (captionLength < 300 || captionLength > 600)
        const url = sourceLink(params.sourceUrl)
        const duration = typeof params.duration === 'number' && params.duration > 0 ? `${params.duration} 秒` : ''
        const ratio = asText(params.ratio) || (isPhoto ? '1:1' : '9:16')
        const size = asText(params.canvasSize).replace('x', ' × ')
        const resolution = asText(params.resolution) || '720p'
        const model = job.modelLabel || job.modelId || '平台默认'
        const audio = [
          (params.sourceAudioApplied ?? params.preserveSourceAudio) === true ? '保留原声' : '',
          (params.modelAudioApplied ?? params.generateAudio) === true ? '模型音频' : '',
        ].filter(Boolean).join(' + ') || '静音'
        const statusClass = job.status === 'succeeded' ? 'badge-success' : job.status === 'failed' ? 'badge-danger' : 'badge-warning'
        const missingResults = job.status === 'succeeded' && !media.length
        const canRetryCaption = isPhoto && job.status === 'succeeded' && params.version === 2 &&
          !!asText(params.photoCaptionError) && media.length > 0 && media.length === params.count
        return (
          <article className={`card clone-history-record ${mode}`} key={job.id}>
            <header className="clone-record-header">
              <div className="clone-record-name"><span className="badge">{label}</span><strong>{title}</strong></div>
              <div className="clone-record-actions">
                <span className={`badge ${statusClass}`}>{statusLabels[job.status] || job.status}</span>
                {canRetryCaption ? (
                  <button type="button" className="btn btn-outline btn-sm" disabled={captionRetryId !== null}
                    onClick={() => void retryCaption(job.id, typeof params.captionRetryRevision === 'number' ? params.captionRetryRevision : 0)}>
                    {captionRetryId === job.id ? '正在提交…' : '重写文案'}
                  </button>
                ) : null}
                {terminalStatuses.has(job.status) ? (
                  <button type="button" className="btn btn-danger-outline btn-sm" disabled={deleting}
                    aria-label={`删除复刻记录：${title}`} onClick={() => setDeleteTarget({ id: job.id, title })}>删除</button>
                ) : null}
              </div>
            </header>
            <RecordFields fields={[
              ['生成时间', new Date(job.createdAt).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })],
              ['目标主体', product],
              [isPhoto ? '平台与画幅' : '视频参数', isPhoto ? [PLATFORM_LABELS[platform] || platform, size || ratio].filter(Boolean).join(' · ') : [duration, resolution, ratio].filter(Boolean).join(' · ')],
              [isPhoto ? '生成结果' : '声音设置', isPhoto ? (job.status === 'succeeded' ? `${media.length} 张图片` : '') : audio],
              [isPhoto ? '生图模型' : '视频模型', model],
            ]} />
            {job.errorMessage ? <p className="clone-record-error">{job.errorMessage}</p> : null}
            {missingSource ? (
              <p className="clone-record-warning">这条记录没有取到原帖图片，内容和原帖画面对不上。请先采集原帖，再重新解析并复刻。</p>
            ) : null}
            {asText(params.photoCaptionError) && !params.captionRetryPending ? <p className="clone-record-warning">图片已保留，成图文案生成失败。{asText(params.photoCaptionError)}</p> : null}
            {job.status === 'queued' && params.captionRetryPending ? <p className="help-text">文案重写已排队。</p> : null}
            {asText(params.videoReviewWarning) ? <p className="clone-record-warning">{asText(params.videoReviewWarning)}</p> : null}
            {asText(params.audioWarning) ? <p className="clone-record-warning">{asText(params.audioWarning)}</p> : null}
            {job.status === 'running' && params.stage === 'photo_caption' ? <p className="help-text">图片已生成，正在根据成图撰写标题和正文。</p> : null}
            {job.status === 'running' && params.stage === 'photo_images' && typeof params.completedPages === 'number' ? (
              <p className="help-text">正在逐页出图，已完成 {params.completedPages} / {asText(String(params.count))} 页。</p>
            ) : null}
            {captionWarning ? <p className="clone-record-warning">正文实际 {captionLength} 字，小红书建议 300–600 字。</p> : null}
            {missingResults ? <p className="help-text">资产库中已无可查看的成品。</p> : null}
            <RecordPlan params={params} assets={media} mode={mode} sourceImages={sourceImageUrls}
              open={isPhoto && job.status === 'succeeded' && data.items[0].job.id === job.id} />
            {url ? (
              <div className="clone-record-links">
                <a className="text-button" href={url} target="_blank" rel="noopener noreferrer">查看原帖 ↗</a>
                <Link to="/clone" className="text-button" state={{
                  reuseRecord: true,
                  mode,
                  sourceUrl: asText(params.sourceUrl),
                  sourceTitle: asText(params.sourceTitle),
                  sourcePlatform: asText(params.sourcePlatform) || platform,
                  productId: typeof params.productId === 'number' && params.productId > 0 ? params.productId : null,
                }}>再次复刻</Link>
              </div>
            ) : null}
          </article>
        )
      })}
      {pages > 1 ? (
        <nav className="clone-history-pagination" aria-label="复刻记录分页">
          <button className="btn btn-outline btn-sm" type="button" disabled={page <= 1 || refreshing || deleting} onClick={() => void load(page - 1)}>上一页</button>
          <span className="help-text tabular">第 {page} / {pages} 页 · {data?.total} 条</span>
          <button className="btn btn-outline btn-sm" type="button" disabled={page >= pages || refreshing || deleting} onClick={() => void load(page + 1)}>下一页</button>
        </nav>
      ) : null}
      <ConfirmModal
        open={Boolean(deleteTarget)}
        title="确认删除复刻记录"
        description={`将删除「${deleteTarget?.title ?? ''}」的任务记录。已生成的图片或视频仍保留在资产库。`}
        confirmText={deleting ? '删除中…' : '确认删除'}
        danger
        onCancel={() => { if (!deleting) setDeleteTarget(null) }}
        onConfirm={() => void remove()}
      />
    </section>
  )
}
