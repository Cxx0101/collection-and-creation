import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, del, post } from '../api'
import { useApp } from '../AppContext'
import { Artwork } from '../Artwork'
import { ConfirmModal, EmptyState, Modal } from '../components'
import { Select } from '../Select'
import { formatMetric, parseSocialMetrics, type SocialMetrics } from '../socialMetrics'
import type { CollectionBatch, CollectionItem, User } from '../types'

const platforms = [
  { id: 'douyin', label: '抖音' },
  { id: 'xiaohongshu', label: '小红书' },
  { id: 'tiktok', label: 'TikTok' },
]

type Keyword = { id: number; keyword: string }

const metricLabels: Record<keyof SocialMetrics, string> = {
  likes: '点赞',
  comments: '评论',
  saves: '收藏',
  shares: '分享',
}

function CollectionMetrics({ raw, detailed = false }: { raw?: string; detailed?: boolean }) {
  const metrics = parseSocialMetrics(raw)
  return (
    <dl className={`collection-metrics tabular${detailed ? ' social-metrics-detail' : ''}`}>
      {(Object.keys(metricLabels) as Array<keyof SocialMetrics>).map((metric) => {
        const value = metrics?.[metric] ?? 0
        return (
          <div key={metric}>
            <dt>{metricLabels[metric]}</dt>
            <dd>{detailed ? value.toLocaleString() : formatMetric(value)}</dd>
          </div>
        )
      })}
    </dl>
  )
}

const batchStatusLabels: Record<string, string> = {
  queued: '排队中',
  running: '采集中',
  succeeded: '已完成',
  failed: '执行失败',
  cancelled: '已取消',
}

function batchStatusClass(status: string) {
  if (status === 'succeeded') return 'badge-success'
  if (status === 'failed' || status === 'cancelled') return 'badge-danger'
  if (status === 'running') return 'badge-accent'
  return 'badge-warning'
}

function cloneSource(item: CollectionItem) {
  const isPhoto = item.contentType === 'image' || (!item.contentType && item.platform === 'xiaohongshu')
  return { sourceUrl: item.url, sourceTitle: item.title, sourcePlatform: item.platform, mode: isPhoto ? 'photo' : 'video' }
}

export default function CollectPage() {
  const { toast, refreshUser, config } = useApp()
  const navigate = useNavigate()
  const location = useLocation()
  const incoming = (location.state || {}) as { keyword?: string }
  const requestedBatch = new URLSearchParams(location.search).get('batch') ?? ''
  const linkedBatch = /^[1-9]\d*$/.test(requestedBatch) ? requestedBatch : 'all'
  const [platform, setPlatform] = useState('douyin')
  const [contentType, setContentType] = useState('video')
  const [days, setDays] = useState('0')
  const [limit, setLimit] = useState('40')
  const [keyword, setKeyword] = useState(incoming.keyword || '防晒衣显瘦穿搭')
  const [pages, setPages] = useState('3')
  const [batches, setBatches] = useState<CollectionBatch[]>([])
  const [items, setItems] = useState<CollectionItem[]>([])
  const [loaded, setLoaded] = useState(false)
  const [batchItems, setBatchItems] = useState<{ batchId: string; batch: CollectionBatch; items: CollectionItem[] } | null>(null)
  const [batchItemsError, setBatchItemsError] = useState('')
  const [batchRetry, setBatchRetry] = useState(0)
  const [keywords, setKeywords] = useState<Keyword[]>([])
  const [batchFilter, setBatchFilter] = useState(linkedBatch)
  const [platformFilter, setPlatformFilter] = useState('all')
  const [sort, setSort] = useState('score')
  const [busy, setBusy] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [detail, setDetail] = useState<CollectionItem | null>(null)
  const [aiOpen, setAiOpen] = useState(false)
  const [aiProduct, setAiProduct] = useState('')
  const [aiResults, setAiResults] = useState<string[]>([])
  const [aiBusy, setAiBusy] = useState(false)
  const [newKeyword, setNewKeyword] = useState('')
  const [deleteBatchOpen, setDeleteBatchOpen] = useState(false)
  const [deleteItem, setDeleteItem] = useState<CollectionItem | null>(null)
  const [visibleCount, setVisibleCount] = useState(30)
  const [deleting, setDeleting] = useState(false)

  const hasActiveBatches = batches.some((batch) => ['queued', 'running'].includes(batch.status))
  const unit = config?.collection.platformPricing?.[platform] ?? config?.collection.creditsPerPage ?? 10
  const pageCount = Number(pages)
  const itemLimit = Number(limit)
  const validPages = Number.isInteger(pageCount) && pageCount >= 1 && pageCount <= 30
  const maxItems = validPages ? Math.min(500, pageCount * 40) : 500
  const validLimit = Number.isInteger(itemLimit) && itemLimit >= 1 && itemLimit <= maxItems
  const listedBatch = batches.find((batch) => String(batch.id) === batchFilter)
  const selectedBatch = listedBatch ?? (batchItems?.batchId === batchFilter ? batchItems.batch : undefined)
  const selectedItems = batchItems?.batchId === batchFilter ? batchItems.items : null

  const load = useCallback(async () => {
    try {
      const [nextBatches, nextItems, nextKeywords] = await Promise.all([
        api<CollectionBatch[]>('/collection/batches'),
        api<CollectionItem[]>('/collection/items'),
        api<Keyword[]>('/collection/keywords'),
      ])
      setBatches(nextBatches)
      setItems(nextItems)
      setKeywords(nextKeywords)
    } catch (e) {
      toast(e instanceof Error ? e.message : '采集数据加载失败', 'error')
    } finally {
      setLoaded(true)
    }
  }, [toast])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (linkedBatch !== 'all') setBatchFilter(linkedBatch)
  }, [linkedBatch, location.key])

  useEffect(() => {
    setBatchItemsError('')
    if (batchFilter === 'all') {
      setBatchItems(null)
      return
    }
    const controller = new AbortController()
    api<{ batch: CollectionBatch; items: CollectionItem[] }>(`/collection/batches/${batchFilter}/items`, { signal: controller.signal })
      .then((data) => {
        if (!controller.signal.aborted) setBatchItems({ batchId: batchFilter, batch: data.batch, items: data.items ?? [] })
      })
      .catch((error) => {
        if (!controller.signal.aborted) setBatchItemsError(error instanceof Error ? error.message : '批次作品加载失败')
      })
    return () => controller.abort()
  }, [batchFilter, listedBatch?.status, listedBatch?.itemCount, batchRetry])

  useEffect(() => {
    if (!hasActiveBatches) return
    let stopped = false
    let timer = 0
    let controller: AbortController | null = null
    const poll = async () => {
      if (stopped) return
      if (document.visibilityState !== 'visible') {
        timer = window.setTimeout(() => void poll(), 4000)
        return
      }
      controller?.abort()
      controller = new AbortController()
      try {
        const nextBatches = await api<CollectionBatch[]>('/collection/batches', { signal: controller.signal })
        if (stopped || controller.signal.aborted) return
        setBatches(nextBatches)
        const stillActive = nextBatches.some((batch) => batch.status === 'queued' || batch.status === 'running')
        if (!stillActive) {
          const nextItems = await api<CollectionItem[]>('/collection/items', { signal: controller.signal })
          if (!stopped && !controller.signal.aborted) setItems(nextItems)
          void refreshUser()
          return
        }
      } catch {
        if (stopped || controller.signal.aborted) return
      }
      if (!stopped) timer = window.setTimeout(() => void poll(), 4000)
    }
    timer = window.setTimeout(() => void poll(), 4000)
    const onVisibility = () => {
      if (document.visibilityState === 'visible' && !stopped) {
        window.clearTimeout(timer)
        void poll()
      }
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      stopped = true
      window.clearTimeout(timer)
      controller?.abort()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [hasActiveBatches, refreshUser])

  useEffect(() => {
    if (batchFilter === 'all' || batchFilter === linkedBatch || !batches.length) return
    if (!batches.some((batch) => String(batch.id) === batchFilter)) setBatchFilter('all')
  }, [batchFilter, batches, linkedBatch])

  const filtered = useMemo(() => {
    const source = batchFilter === 'all' ? items : (selectedItems ?? [])
    const list = source.filter(
      (item) =>
        (batchFilter === 'all' || String(item.batchId) === batchFilter) &&
        (platformFilter === 'all' || item.platform === platformFilter),
    )
    if (sort === 'score') return [...list].sort((a, b) => b.heat - a.heat)
    return [...list].sort((a, b) => +new Date(b.createdAt) - +new Date(a.createdAt))
  }, [batchFilter, selectedItems, items, platformFilter, sort])

  useEffect(() => {
    setVisibleCount(30)
  }, [batchFilter, platformFilter, sort])

  const visibleItems = useMemo(() => filtered.slice(0, visibleCount), [filtered, visibleCount])

  const submit = async () => {
    if (busy) return
    if (!keyword.trim()) return toast('请输入采集关键词', 'error')
    if (!validPages || !validLimit) {
      setAdvancedOpen(true)
      return toast('请输入有效的目标条数和翻页上限', 'error')
    }
    setBusy(true)
    try {
      const data = await post<{ batch: CollectionBatch; user: User }>('/collection/batches', {
        platform,
        keyword: keyword.trim(),
        pages: pageCount,
        limit: itemLimit,
        contentType,
        days: Number(days),
      })
      await load()
      await refreshUser()
      toast(`采集任务 #${data.batch.id} 已提交，预冻结 ${data.batch.creditsCharged} 积分`, 'success')
    } catch (e) {
      toast(e instanceof Error ? e.message : '采集任务提交失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const requestRemoveBatch = () => {
    if (selectedBatch) setDeleteBatchOpen(true)
  }

  const removeBatch = async () => {
    if (!selectedBatch || deleting) return
    const targetId = selectedBatch.id
    setDeleting(true)
    try {
      await del(`/collection/batches/${targetId}`)
      setBatchFilter('all')
      setItems((current) => current.filter((row) => row.batchId !== targetId))
      setBatches((current) => current.filter((row) => row.id !== targetId))
      setDeleteBatchOpen(false)
      await refreshUser()
      toast('已删除采集批次')
    } catch (e) {
      toast(e instanceof Error ? e.message : '删除失败', 'error')
    } finally {
      setDeleting(false)
    }
  }

  const removeItem = async () => {
    if (!deleteItem || deleting) return
    const target = deleteItem
    setDeleting(true)
    try {
      await del(`/collection/items/${target.id}`)
      setItems((current) => current.filter((row) => row.id !== target.id))
      setBatchItems((current) => current && { ...current, items: current.items.filter((row) => row.id !== target.id) })
      setBatches((current) =>
        current.map((batch) => batch.id === target.batchId
          ? { ...batch, itemCount: Math.max(0, (batch.itemCount || 0) - 1) }
          : batch),
      )
      setDetail(null)
      setDeleteItem(null)
      toast('已删除该采集作品')
    } catch (e) {
      toast(e instanceof Error ? e.message : '删除失败', 'error')
    } finally {
      setDeleting(false)
    }
  }

  const addKeyword = async () => {
    if (!newKeyword.trim()) return
    try {
      const row = await post<Keyword>('/collection/keywords', { keyword: newKeyword.trim() })
      setKeywords((current) => [row, ...current])
      setNewKeyword('')
      toast('关键词已添加', 'success')
    } catch (e) {
      toast(e instanceof Error ? e.message : '添加失败', 'error')
    }
  }

  const removeKeyword = async (row: Keyword) => {
    try {
      await del(`/collection/keywords/${row.id}`)
      setKeywords((current) => current.filter((item) => item.id !== row.id))
    } catch (e) {
      toast(e instanceof Error ? e.message : '删除失败', 'error')
    }
  }

  const aiExtract = async () => {
    if (aiBusy) return
    setAiBusy(true)
    try {
      const data = await post<{ keywords: string[]; creditsCharged: number }>('/collection/ai-keywords', { product: aiProduct, topic: keyword })
      setAiResults(data.keywords)
      await refreshUser()
      if (data.creditsCharged > 0) toast(`已消耗 ${data.creditsCharged} 积分完成关键词提炼`, 'success')
    } catch (e) {
      toast(e instanceof Error ? e.message : '关键词提炼失败', 'error')
    } finally {
      setAiBusy(false)
    }
  }

  const applyAiKeyword = async (item: string) => {
    setKeyword(item)
    setAiOpen(false)
    if (keywords.some((row) => row.keyword === item)) return
    try {
      const row = await post<Keyword>('/collection/keywords', { keyword: item })
      setKeywords((current) => [row, ...current.filter((entry) => entry.id !== row.id)])
    } catch (error) {
      toast(error instanceof Error ? error.message : '加入常用关键词失败', 'error')
    }
  }

  return (
    <section id="view-collect" className="view-section active" aria-label="爆款采集中心">
      <div className="page-head">
        <div>
          <h1 className="page-title">爆款采集中心</h1>
          <p className="page-sub">按关键词采集短视频和图文笔记，结果仅自己可见。</p>
        </div>
      </div>

      <form className="card collection-form" onSubmit={(event) => {
        event.preventDefault()
        void submit()
      }}>
        <div className="collection-form-main">
          <div className="field collection-search-field">
            <div className="field-label">
              <label htmlFor="collection-keyword">搜索关键词</label>
              <button type="button" className="collection-ai-action" onClick={() => setAiOpen(true)}>
                AI 提炼关键词
              </button>
            </div>
            <input id="collection-keyword" className="input" type="text" required placeholder="输入要采集的关键词" value={keyword} onChange={(event) => setKeyword(event.target.value)} />
          </div>
          <div className="field">
            <span className="field-label">目标平台</span>
            <Select
              className="select"
              aria-label="目标平台"
              value={platform}
              onChange={(event) => {
                setPlatform(event.target.value)
                setDays('0')
              }}
            >
              {platforms.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <span className="field-label">作品形态</span>
            <Select className="select" aria-label="作品形态" value={contentType} onChange={(event) => setContentType(event.target.value)}>
              <option value="video">短视频</option>
              <option value="image">图文笔记</option>
            </Select>
          </div>
          <div className="collection-submit">
            <span className="collection-cost tabular" id="collection-cost" aria-live="polite">
              {validPages ? `最多预冻结 ${pageCount * unit} 积分` : '请输入有效的翻页上限'}
            </span>
            <button type="submit" className="btn btn-accent" aria-describedby="collection-cost" disabled={busy}>
              {busy ? '提交中…' : '开始采集'}
            </button>
          </div>
        </div>

        <div className="collection-keyword-row">
          <div className="chip-row">
            {keywords.map((row) => (
              <span key={row.id} className="chip">
                <button type="button" className="collection-keyword" onClick={() => setKeyword(row.keyword)}>{row.keyword}</button>
                <button type="button" className="collection-keyword-remove" onClick={() => removeKeyword(row)} aria-label={`删除 ${row.keyword}`}>
                  ×
                </button>
              </span>
            ))}
          </div>
          <div className="collection-keyword-add">
            <input className="input" aria-label="新增常用关键词" placeholder="新增关键词" value={newKeyword} onChange={(event) => setNewKeyword(event.target.value)} onKeyDown={(event) => {
              if (event.key !== 'Enter' || event.nativeEvent.isComposing) return
              event.preventDefault()
              void addKeyword()
            }} />
            <button type="button" className="btn btn-outline btn-sm" onClick={addKeyword}>添加</button>
          </div>
          <button
            type="button"
            className="btn btn-outline btn-sm collection-advanced-toggle"
            aria-expanded={advancedOpen}
            aria-controls="collection-advanced"
            onClick={() => setAdvancedOpen((current) => !current)}
          >
            高级设置
          </button>
        </div>

        <div id="collection-advanced" hidden={!advancedOpen}>
          {advancedOpen ? <div className="collection-advanced-fields">
          <div className="field">
            <span className="field-label">发布时间范围</span>
            <Select className="select" aria-label="发布时间范围" value={days} onChange={(event) => setDays(event.target.value)}>
              <option value="0">不限时间</option>
              {platform === 'xiaohongshu' ? (
                <>
                  <option value="1">近 1 天</option>
                  <option value="7">近 7 天</option>
                  <option value="180">近 180 天</option>
                </>
              ) : null}
            </Select>
          </div>
          <div className="field">
            <label className="field-label" htmlFor="collection-limit">目标条数 <span className="collection-field-note">最多 {maxItems} 条</span></label>
            <input
              id="collection-limit"
              className="input tabular"
              type="number"
              min={1}
              max={maxItems}
              value={limit}
              required
              onChange={(event) => {
                const next = event.target.value
                setLimit(next === '' ? next : String(Math.min(maxItems, Math.max(1, Math.round(Number(next))))))
              }}
            />
          </div>
          <div className="field">
            <label className="field-label" htmlFor="collection-pages">最大翻页上限 <span className="collection-field-note">{unit} 积分 / 页</span></label>
            <input
              id="collection-pages"
              className="input tabular"
              type="number"
              min={1}
              max={30}
              value={pages}
              required
              onChange={(event) => {
                const next = event.target.value
                setPages(next)
                const pageValue = Number(next)
                if (Number.isInteger(pageValue) && pageValue >= 1) {
                  setLimit((current) => String(Math.min(Math.min(500, pageValue * 40), Math.max(1, Number(current) || 1))))
                }
              }}
            />
          </div>
          </div> : null}
        </div>
      </form>

      <div className="collection-result-bar">
        <h2>采集结果</h2>
        <div className="collection-result-filters">
          <Select className="select collection-batch-filter" aria-label="采集批次" value={batchFilter} onChange={(event) => setBatchFilter(event.target.value)}>
            <option value="all">全部采集批次（{batches.length}）</option>
            {batchFilter !== 'all' && !listedBatch ? <option value={batchFilter}>批次 #{batchFilter}{selectedBatch ? ` · ${selectedBatch.keyword}` : ''}</option> : null}
            {batches.map((batch) => (
              <option key={batch.id} value={batch.id}>
                {batch.keyword}（{platforms.find((item) => item.id === batch.platform)?.label || batch.platform} · {batch.pagesFetched}页）
              </option>
            ))}
          </Select>
          <Select className="select" aria-label="筛选平台" value={platformFilter} onChange={(event) => setPlatformFilter(event.target.value)}>
            <option value="all">全部平台</option>
            {platforms.map((item) => (
              <option key={item.id} value={item.id}>
                {item.label}
              </option>
            ))}
          </Select>
          <Select className="select" aria-label="结果排序" value={sort} onChange={(event) => setSort(event.target.value)}>
            <option value="score">按热度分降序</option>
            <option value="newest">按采集时间</option>
          </Select>
          {selectedBatch ? <button type="button" className="btn btn-danger-outline btn-sm" onClick={requestRemoveBatch}>删除当前批次</button> : null}
        </div>
      </div>

      {selectedBatch ? (
        <article className={`collection-task-card is-${selectedBatch.status}`}>
          <div className="collection-task-title">
            <strong>采集任务 #{selectedBatch.id}</strong>
            <span className={`badge ${batchStatusClass(selectedBatch.status)}`}>{batchStatusLabels[selectedBatch.status] || selectedBatch.status}</span>
          </div>
          <div className="collection-task-meta">
            {selectedBatch.keyword} · {platforms.find((item) => item.id === selectedBatch.platform)?.label || selectedBatch.platform}
            {' · '}{selectedBatch.pagesFetched}/{selectedBatch.pages} 页 · {selectedBatch.itemCount} 条
          </div>
          {selectedBatch.errorMessage ? (
            <div className={selectedBatch.status === 'failed' ? 'collection-task-error' : 'collection-task-note'}>
              {selectedBatch.errorMessage}
            </div>
          ) : null}
        </article>
      ) : null}

      {batchItemsError ? (
        <EmptyState>
          <p role="alert">{batchItemsError}</p>
          <button type="button" className="btn btn-outline btn-sm" onClick={() => setBatchRetry((current) => current + 1)}>重试加载批次</button>
        </EmptyState>
      ) : null}
      {filtered.length ? (
        <>
          <div className="grid-5">
            {visibleItems.map((item) => {
              const platformLabel = platforms.find((row) => row.id === item.platform)?.label || item.platform
              const source = cloneSource(item)
              const itemMode = source.mode
              return (
                <article className="aligned-card media-list-card" key={item.id}>
                  <div className="art-thumb collect-art-thumb">
                    <Artwork
                      seed={item.seed}
                      label={item.author ? `@${item.author.replace(/^@/, '')}` : '@热门创作者'}
                      sublabel={`${platformLabel} · ${itemMode === 'photo' ? '图文笔记' : `${item.duration || 15}s 视频`}`}
                      url={item.coverUrl}
                    />
                    <div className="thumb-overlay-top">
                      <span className="thumb-pill">{platformLabel}</span>
                      <span className="thumb-pill score tabular">热度 {item.heat}</span>
                    </div>
                  </div>
                  <div className="card-body-flex">
                    <h3 className="media-card-title" title={item.title}>{item.title}</h3>
                    <CollectionMetrics raw={item.metrics} />
                  </div>
                  <div className="card-footer-stick">
                    <div className="collection-card-actions">
                      <button type="button" className="btn btn-outline btn-sm" onClick={() => setDetail(item)}>
                        详情
                      </button>
                      <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setDeleteItem(item)}>
                        删除
                      </button>
                    </div>
                    <button
                      type="button"
                      className="btn btn-accent btn-sm"
                      onClick={() => navigate('/clone', { state: source })}
                    >
                      {itemMode === 'photo' ? '图文复刻' : '视频复刻'}
                    </button>
                  </div>
                </article>
              )
            })}
          </div>
          {filtered.length > visibleCount ? (
            <div style={{ display: 'flex', justifyContent: 'center', marginTop: 16 }}>
              <button type="button" className="btn btn-outline" onClick={() => setVisibleCount((current) => current + 30)}>
                加载更多（已显示 {visibleItems.length} / {filtered.length}）
              </button>
            </div>
          ) : null}
        </>
      ) : batchItemsError ? null : (
        <EmptyState>{!loaded
          ? '正在读取采集任务…'
          : batchFilter !== 'all' && !selectedItems
            ? '正在加载批次作品…'
            : selectedBatch && ['queued', 'running'].includes(selectedBatch.status)
              ? '采集任务正在处理，结果会自动更新。'
              : '当前筛选下暂无采集作品。'}</EmptyState>
      )}

      <Modal open={Boolean(detail)} title="爆款作品详情（私有采集库）" onClose={() => setDetail(null)} footer={
        detail ? (
          <>
            <button type="button" className="btn btn-outline" disabled={!detail.url} onClick={async () => {
              try {
                await navigator.clipboard.writeText(detail.url)
                toast('已复制源链接', 'success')
              } catch {
                toast('复制失败，可在详情中选中链接并手动复制', 'error')
              }
            }}>
              复制链接
            </button>
            <button type="button" className="btn btn-accent" onClick={() => navigate('/clone', { state: cloneSource(detail) })}>
              立即去复刻
            </button>
          </>
        ) : null
      }>
        {detail ? (
          <>
            <h4 className="media-detail-title">{detail.title}</h4>
            <div className="art-thumb collect-art-thumb" style={{ marginBottom: 0 }}>
              <Artwork seed={detail.seed} label={detail.title} sublabel={detail.author} url={detail.coverUrl} />
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit,minmax(110px,1fr))', gap: 10 }} className="tabular">
              {[
                ['平台', platforms.find((row) => row.id === detail.platform)?.label || detail.platform],
                ['热度', String(detail.heat)],
                ['批次', `#${detail.batchId}`],
                ['采集时间', new Date(detail.createdAt).toLocaleDateString()],
              ].map(([label, value]) => (
                <div key={label} className="card" style={{ padding: 10, textAlign: 'center' }}>
                  <div className="help-text">{label}</div>
                  <strong>{value}</strong>
                </div>
              ))}
            </div>
            <CollectionMetrics raw={detail.metrics} detailed />
            <div className="help-text">数据仅当前账号可见；封面与素材已由服务端统一转存对象存储，来源链接：{detail.url || '—'}</div>
          </>
        ) : null}
      </Modal>

      <Modal
        open={aiOpen}
        title="AI 提炼关键词"
        onClose={() => setAiOpen(false)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setAiOpen(false)}>
              关闭
            </button>
            <button type="button" className="btn btn-accent" onClick={aiExtract} disabled={aiBusy}>
              {aiBusy ? '提炼中…' : '提炼关键词'}
            </button>
          </>
        }
      >
        <div className="field">
          <span className="field-label">商品名称 / 卖点描述</span>
          <textarea className="textarea" value={aiProduct} onChange={(event) => setAiProduct(event.target.value)} placeholder="如：冰感原纱防晒衣，UPF100+，轻薄透气，适合夏日通勤..." />
        </div>
        {aiResults.length ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <span className="help-text">点击关键词填入搜索框，同时加入下方常用关键词。</span>
            <div className="chip-row">
              {aiResults.map((item) => (
                <button key={item} type="button" className="chip" onClick={() => void applyAiKeyword(item)}>
                  {item}
                </button>
              ))}
            </div>
          </div>
        ) : (
          <div className="help-text">系统会从商品主体、使用场景、内容形式三个维度生成可采集关键词。</div>
        )}
      </Modal>

      <ConfirmModal
        open={deleteBatchOpen}
        title="确认删除"
        description={
          selectedBatch
            ? `将永久删除采集批次「${selectedBatch.keyword}」及其名下全部作品，此操作不可恢复。`
            : '此操作将会永久删除当前采集批次及其名下全部作品，且不可恢复。'
        }
        confirmText={deleting ? '删除中…' : '确认删除'}
        danger
        busy={deleting}
        onCancel={() => setDeleteBatchOpen(false)}
        onConfirm={() => void removeBatch()}
      />
      <ConfirmModal
        open={Boolean(deleteItem)}
        title="确认删除"
        description={deleteItem ? `将永久删除采集作品「${deleteItem.title}」，此操作不可恢复。` : '此操作不可恢复。'}
        confirmText={deleting ? '删除中…' : '确认删除'}
        danger
        busy={deleting}
        onCancel={() => setDeleteItem(null)}
        onConfirm={() => void removeItem()}
      />
    </section>
  )
}
