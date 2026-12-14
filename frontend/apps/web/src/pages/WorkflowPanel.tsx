import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { api, del, patch, post, put } from '../api'
import { useApp } from '../AppContext'
import { ConfirmModal, EmptyState, Modal } from '../components'
import { ArrowRightIcon } from '../icons'
import { Select } from '../Select'
import type { Asset, ModelCatalog, ModelOption, Product, PublicConfig, Workflow, WorkflowConfig, WorkflowRun, WorkflowSchedule, WorkflowTool } from '../types'
import { isCloneTool, WORKFLOW_TOOLS, workflowModels, WorkflowGenerationFields, WorkflowReferencePicker, WorkflowScheduleFields, workflowScheduleLabel } from './WorkflowFields'

const PLATFORMS: Record<string, string> = { douyin: '抖音', xiaohongshu: '小红书', tiktok: 'TikTok' }
const DEFAULT_COLLECTION = { platform: 'douyin', keyword: '', pages: 1, limit: 20, contentType: 'video', days: 0 }
const RUN_LABELS = { queued: '排队中', running: '运行中', succeeded: '已完成', failed: '失败' }

type WorkflowMode = 'both' | 'collect' | WorkflowTool
type WorkflowForm = {
  id?: number
  name: string
  schedule: string
  scheduleConfig: WorkflowSchedule
  intervalUnit: number
  enabled: boolean
  mode: WorkflowMode
  collection: NonNullable<WorkflowConfig['collection']>
  generation: NonNullable<WorkflowConfig['generation']>
}
type History = { runs: WorkflowRun[]; assets: Record<number, Asset[]> }
type ModelCatalogState = { models: ModelOption[] } | { error: string }

function activeRun(run?: WorkflowRun) {
  return run?.status === 'queued' || run?.status === 'running'
}

function runBadge(run: WorkflowRun) {
  return run.status === 'succeeded' ? 'badge-success' : run.status === 'failed' ? 'badge-danger' : 'badge-warning'
}

function runStage(run: WorkflowRun) {
  if (run.stage === 'collect') return '作品采集'
  if (run.stage === 'analyze') return '原作品结构解析'
  return WORKFLOW_TOOLS[run.tool ?? 'image'].label
}

function formatRunDate(value: string) {
  return new Date(value).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
}

function workflowEstimate(settings: WorkflowConfig, config: PublicConfig | null, model?: ModelOption) {
  const collect = settings.collection
  const generate = settings.generation
  if ((collect && !config) || (generate && !model)) return null
  const collectionCost = collect
    ? (config?.collection.platformPricing?.[collect.platform] ?? config?.collection.creditsPerPage ?? 0) * collect.pages
    : 0
  let generationCost = 0
  if (generate && model) {
    const tool = generate.tool ?? 'image'
    if (isCloneTool(tool)) return null
    if (WORKFLOW_TOOLS[tool].capability === 'video') {
      const resolution = generate.resolution ?? '720p'
      const override = resolution === '480p' ? model.credits480p : resolution === '1080p' ? model.credits1080p : model.credits720p
      const unit = model.unit === '秒' && override && override > 0 ? override : model.credits
      generationCost = unit * (generate.duration ?? 10)
    } else {
      generationCost = model.credits * (tool === 'article' || model.unit === '次' ? 1 : generate.count)
    }
  }
  return collectionCost + generationCost
}

export default function WorkflowPanel({ onPreviewAsset }: { onPreviewAsset: (asset: Asset) => void }) {
  const { config, refreshUser, toast } = useApp()
  const models = config?.models ?? []
  const [workflows, setWorkflows] = useState<Workflow[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState('')
  const [form, setForm] = useState<WorkflowForm | null>(null)
  const [referencePicker, setReferencePicker] = useState<{ index: number; label: string } | null>(null)
  const referenceTrigger = useRef<HTMLButtonElement | null>(null)
  const [modelCatalog, setModelCatalog] = useState<ModelCatalogState | null>(null)
  const [modelRetry, setModelRetry] = useState(0)
  const [formError, setFormError] = useState('')
  const [saving, setSaving] = useState(false)
  const [media, setMedia] = useState<{ assets: Asset[]; products: Product[] }>({ assets: [], products: [] })
  const [mediaLoading, setMediaLoading] = useState(false)
  const [mediaError, setMediaError] = useState('')
  const [historyTarget, setHistoryTarget] = useState<Workflow | null>(null)
  const [history, setHistory] = useState<History | null>(null)
  const [historyError, setHistoryError] = useState('')
  const [historyRetry, setHistoryRetry] = useState(0)
  const [confirmation, setConfirmation] = useState<{ action: 'run' | 'delete'; row: Workflow } | null>(null)
  const [busyId, setBusyId] = useState<number | null>(null)
  const listRequest = useRef<AbortController | null>(null)
  const running = workflows.some((row) => activeRun(row.latestRun))
  const formOpen = form !== null
  const formTool = form?.mode === 'both' ? 'image' : form?.mode
  const mediaKind = formTool && formTool !== 'collect' ? (isCloneTool(formTool) ? 'products' : 'assets') : null

  useEffect(() => {
    if (referencePicker) return
    referenceTrigger.current?.focus()
    referenceTrigger.current = null
  }, [referencePicker])

  useEffect(() => {
    if (!formOpen) return
    const controller = new AbortController()
    void api<ModelCatalog>('/models/catalog', { signal: controller.signal })
      .then((catalog) => {
        if (!Array.isArray(catalog?.platform)) throw new Error('模型目录响应异常，请稍后重试。')
        if (!controller.signal.aborted) setModelCatalog({ models: catalog.platform })
      })
      .catch((error) => {
        if (!controller.signal.aborted) {
          setModelCatalog({ error: error instanceof Error ? error.message : '请稍后重试。' })
        }
      })
    return () => controller.abort()
  }, [formOpen, modelRetry])

  useEffect(() => {
    if (!mediaKind) return
    const controller = new AbortController()
    setMediaLoading(true)
    setMediaError('')
    const request = mediaKind === 'products'
      ? api<Product[]>('/products', { signal: controller.signal }).then((rows) => ({
        products: (rows ?? []).filter((product) => product.images?.some((image) => image.url)),
      }))
      : api<Asset[]>('/assets?kind=image', { signal: controller.signal }).then((rows) => ({
        assets: (rows ?? []).filter((asset) => asset.objectKey),
      }))
    void request.then((result) => {
      if (!controller.signal.aborted) setMedia((current) => ({ ...current, ...result }))
    }).catch((error) => {
      if (!controller.signal.aborted) setMediaError(error instanceof Error ? error.message : '素材列表加载失败')
    }).finally(() => {
      if (!controller.signal.aborted) setMediaLoading(false)
    })
    return () => controller.abort()
  }, [mediaKind])

  const load = useCallback(async (foreground = false) => {
    listRequest.current?.abort()
    const controller = new AbortController()
    listRequest.current = controller
    if (foreground) setLoading(true)
    try {
      const data = await api<Workflow[]>('/workflows', { signal: controller.signal })
      if (!controller.signal.aborted) {
        setWorkflows(data ?? [])
        setListError('')
      }
    } catch (error) {
      if (!controller.signal.aborted && foreground) {
        setListError(error instanceof Error ? error.message : '流水线加载失败')
      }
    } finally {
      if (!controller.signal.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load(true)
    return () => listRequest.current?.abort()
  }, [load])

  useEffect(() => {
    if (loading || !running) return
    let stopped = false
    let timer = 0
    const poll = () => {
      if (stopped) return
      if (document.visibilityState === 'visible') {
        void load().finally(() => {
          if (!stopped) timer = window.setTimeout(poll, 4000)
        })
      } else {
        timer = window.setTimeout(poll, 4000)
      }
    }
    timer = window.setTimeout(poll, 4000)
    const onVisibility = () => {
      if (document.visibilityState === 'visible' && !stopped) {
        window.clearTimeout(timer)
        void load().finally(() => {
          if (!stopped) timer = window.setTimeout(poll, 4000)
        })
      }
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      stopped = true
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [loading, running, load])

  const wasRunning = useRef(false)
  useEffect(() => {
    if (wasRunning.current && !running) void refreshUser()
    wasRunning.current = running
  }, [running, refreshUser])

  const historyID = historyTarget?.id
  const latest = workflows.find((row) => row.id === historyID)?.latestRun
  useEffect(() => {
    if (!historyID) return
    const controller = new AbortController()
    void api<History>(`/workflows/${historyID}/runs`, { signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) return
        setHistory(result)
        setHistoryError('')
      })
      .catch((error) => {
        if (!controller.signal.aborted) setHistoryError(error instanceof Error ? error.message : '运行记录加载失败')
      })
    return () => controller.abort()
  }, [historyID, latest?.id, latest?.status, latest?.stage, latest?.collectionId, latest?.studioJobId, historyRetry])

  function defaultGeneration(tool: WorkflowTool) {
    return {
      tool, modelId: '', prompt: '', duration: 10,
      count: tool === 'apparel_set' ? 6 : tool === 'clone_photo' ? 3 : 1,
    }
  }

  function openForm(row?: Workflow) {
    setFormError('')
    setModelCatalog(null)
    const scheduleConfig = row?.scheduleConfig ?? {}
    const minutes = scheduleConfig.intervalMinutes ?? 60
    const tool = row?.config?.generation?.tool ?? 'image'
    setForm({
      id: row?.id,
      name: row?.name ?? '',
      schedule: (row?.configured && row?.schedule) || 'manual',
      scheduleConfig,
      intervalUnit: minutes % 1440 === 0 ? 1440 : minutes % 60 === 0 ? 60 : 1,
      enabled: row ? row.configured && row.enabled : true,
      mode: row?.config?.collection && !row.config.generation ? 'collect'
        : row?.config?.generation && !row.config.collection ? tool : 'both',
      collection: row?.config?.collection ?? { ...DEFAULT_COLLECTION },
      generation: row?.config?.generation ?? defaultGeneration('image'),
    })
  }

  const availableModels = modelCatalog && 'models' in modelCatalog && formTool && formTool !== 'collect'
    ? workflowModels(modelCatalog.models, formTool)
    : []
  const modelError = modelCatalog && 'error' in modelCatalog ? modelCatalog.error : ''
  const settings: WorkflowConfig = form ? {
    collection: form.mode === 'both' || form.mode === 'collect' ? form.collection : undefined,
    generation: formTool && formTool !== 'collect' ? {
      ...form.generation,
      tool: formTool,
      modelId: form.generation.modelId || availableModels[0]?.modelId || '',
    } : undefined,
  } : {}
  const selectedModel = availableModels.find((model) => model.modelId === settings.generation?.modelId)
  const estimate = workflowEstimate(settings, config, selectedModel)

  function selectReference(id: number) {
    const generation = settings.generation
    if (!form || !generation || !referencePicker) return
    const references = generation.referenceIds ?? []
    const { index } = referencePicker
    const next = Array.from({ length: Math.max(index + 1, references.length) }, (_, slot) => references[slot] ?? 0)
    next[index] = id
    setForm({ ...form, generation: { ...generation, referenceIds: next } })
    setFormError('')
    setReferencePicker(null)
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!form || saving) return
    if (settings.generation && !selectedModel) {
      setFormError('请选择可用的平台模型。')
      return
    }
    if (settings.generation) {
      const generation = settings.generation
      const tool = generation.tool ?? 'image'
      const references = generation.referenceIds ?? []
      const filledReferences = references.filter(Boolean)
      const requiredReferences = WORKFLOW_TOOLS[tool].references
      const missingIndex = requiredReferences.findIndex((_, index) => !references[index])
      if (missingIndex >= 0) {
        setFormError(`请选择${requiredReferences[missingIndex]}。`)
        return
      }
      if (references.slice(0, filledReferences.length).some((id) => !id)) {
        setFormError('请按顺序填写参考图，或清除后面的图片。')
        return
      }
      if (tool === 'clone_video' && !generation.productId) {
        setFormError('请选择带参考图的目标商品。')
        return
      }
      generation.referenceIds = filledReferences
    }
    setSaving(true)
    setFormError('')
    try {
      const scheduleConfig = form.schedule === 'interval'
        ? { intervalMinutes: form.scheduleConfig.intervalMinutes ?? form.intervalUnit }
        : form.scheduleConfig
      const body = { name: form.name, schedule: form.schedule, scheduleConfig, enabled: form.enabled, settings }
      const row = form.id ? await put<Workflow>(`/workflows/${form.id}`, body) : await post<Workflow>('/workflows', body)
      setWorkflows((current) => form.id
        ? current.map((item) => item.id === row.id ? { ...row, latestRun: item.latestRun } : item)
        : [row, ...current])
      setForm(null)
      toast('流水线已保存', 'success')
      void load()
    } catch (error) {
      setFormError(error instanceof Error ? error.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  function openHistory(row: Workflow) {
    setHistory(null)
    setHistoryError('')
    setHistoryTarget(row)
  }

  async function applyAction() {
    if (!confirmation || busyId !== null) return
    const { row, action } = confirmation
    setBusyId(row.id)
    try {
      if (action === 'delete') {
        await del(`/workflows/${row.id}`)
        setWorkflows((current) => current.filter((item) => item.id !== row.id))
        toast('流水线已删除', 'success')
      } else {
        const run = await post<WorkflowRun>(`/workflows/${row.id}/run`)
        setWorkflows((current) => current.map((item) => item.id === row.id ? { ...item, latestRun: run } : item))
        openHistory(row)
        toast(`运行 #${run.id} 已排队`, 'success')
      }
      setConfirmation(null)
    } catch (error) {
      toast(error instanceof Error ? error.message : '操作失败', 'error')
    } finally {
      setBusyId(null)
      void load()
    }
  }

  async function toggle(row: Workflow) {
    if (busyId !== null) return
    setBusyId(row.id)
    try {
      const saved = await patch<Workflow>(`/workflows/${row.id}/enabled`, { enabled: !row.enabled })
      setWorkflows((current) => current.map((item) => item.id === row.id ? { ...saved, latestRun: item.latestRun } : item))
    } catch (error) {
      toast(error instanceof Error ? error.message : '启停失败', 'error')
    } finally {
      setBusyId(null)
      void load()
    }
  }

  return (
    <section className="workflow-panel" aria-labelledby="workflow-heading">
      <div className="page-head">
        <div>
          <h2 id="workflow-heading">自动化流水线</h2>
          <p className="page-sub">自定义采集、创作与复刻的执行时间。运行进度和成品会自动保存。</p>
        </div>
        <button type="button" className="btn btn-accent" onClick={() => openForm()}>＋ 新建流水线</button>
      </div>

      {loading ? <EmptyState><span role="status">正在加载流水线…</span></EmptyState> : listError ? (
        <EmptyState>
          <p role="alert">{listError}</p>
          <button type="button" className="btn btn-outline" onClick={() => void load(true)}>重试加载</button>
        </EmptyState>
      ) : workflows.length ? (
        <div className="grid-2">
          {workflows.map((row) => {
            const run = row.latestRun
            const collect = row.config?.collection
            const generate = row.config?.generation
            const tool = generate?.tool ?? 'image'
            const toolInfo = WORKFLOW_TOOLS[tool]
            const model = models.find((option) => option.modelId === generate?.modelId)
            const currentEstimate = row.config ? workflowEstimate(row.config, config, model) : null
            return (
              <article key={row.id} className="aligned-card workflow-card">
                <div className="workflow-card-heading">
                  <h3>{row.name}</h3>
                  <span className={`badge ${!row.configured ? 'badge-warning' : row.enabled ? 'badge-success' : ''}`}>
                    {!row.configured ? '待配置' : row.enabled ? '已启用' : '已暂停'}
                  </span>
                </div>
                {row.configured ? (
                  <>
                    <div className="workflow-metadata">
                      <span>{workflowScheduleLabel(row)}{row.schedule !== 'manual' ? '（北京时间）' : ''}</span>
                      <span>预估 {currentEstimate ?? row.estimatedCredits} 积分/次</span>
                      {row.nextRunAt ? <span>下次运行 {formatRunDate(row.nextRunAt)}</span> : null}
                    </div>
                    <ol className="workflow-stages" aria-label="执行步骤">
                      {collect ? <li><strong>关键词采集</strong><span>{PLATFORMS[collect.platform]} · {collect.keyword}</span></li> : null}
                      {generate && isCloneTool(tool) ? <li><strong>原作品结构解析</strong><span>自动提取逐页或分镜方案</span></li> : null}
                      {generate ? <li><strong>{toolInfo.label}</strong><span>
                        {toolInfo.capability === 'video' ? `${generate.duration ?? 10} 秒 · ` : tool !== 'article' ? `${generate.count} ${tool === 'clone_photo' ? '页' : '张'} · ` : ''}
                        {model?.displayName ?? generate.modelId}
                      </span></li> : null}
                      <li><strong>自动归档</strong><span>{collect && generate ? '采集批次与资产库' : collect ? '采集批次' : '个人资产库'}</span></li>
                    </ol>
                  </>
                ) : <p className="help-text">打开编辑，填写采集或生成参数后即可运行。</p>}
                <div className="workflow-last-run" aria-live="polite">
                  {run ? <>
                    <span className={`badge ${runBadge(run)}`}>{RUN_LABELS[run.status]}</span>
                    <span>{activeRun(run) ? runStage(run) : `最近运行 ${formatRunDate(run.createdAt)}`}</span>
                  </> : '尚无运行记录'}
                </div>
                <div className="workflow-actions">
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => openForm(row)}>编辑</button>
                  {row.configured ? <button type="button" className="btn btn-outline btn-sm" disabled={busyId !== null} onClick={() => void toggle(row)}>{row.enabled ? '暂停' : '启用'}</button> : null}
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => openHistory(row)}>运行记录</button>
                  <button type="button" className="btn btn-danger-outline btn-sm" disabled={activeRun(run) || busyId !== null} onClick={() => setConfirmation({ action: 'delete', row })}>删除</button>
                  <button type="button" className="btn btn-accent btn-sm workflow-run-button" disabled={!row.configured || !row.enabled || activeRun(run) || busyId !== null} onClick={() => setConfirmation({ action: 'run', row: { ...row, estimatedCredits: currentEstimate ?? row.estimatedCredits } })}>立即运行</button>
                </div>
              </article>
            )
          })}
        </div>
      ) : <EmptyState>还没有流水线。新建后可手动运行或设定周期。</EmptyState>}

      <Modal open={Boolean(form)} title={form?.id ? '编辑自动化流水线' : '新建自动化流水线'} wide
        closeDisabled={saving} inactive={referencePicker !== null} onClose={() => setForm(null)}
        footer={<>
          <button type="button" className="btn btn-outline" disabled={saving} onClick={() => setForm(null)}>取消</button>
          <button type="submit" form="workflow-form" className="btn btn-accent" disabled={saving || Boolean(settings.generation && !selectedModel)}>{saving ? '保存中…' : '保存流水线'}</button>
        </>}>
        {form ? (
          <form id="workflow-form" className="workflow-form" onSubmit={(event) => void save(event)}>
            <fieldset disabled={saving}>
              <div className="grid-2">
                <label className="field"><span className="field-label">流水线名称</span>
                  <input className="input" required maxLength={64} value={form.name} onChange={(event) => setForm({ ...form, name: event.target.value })} />
                </label>
                <label className="field"><span className="field-label">执行步骤</span>
                  <Select aria-label="执行步骤" disabled={saving} value={form.mode} onChange={(event) => {
                    const mode = event.target.value as WorkflowMode
                    const tool = mode === 'collect' ? undefined : mode === 'both' ? 'image' : mode
                    setForm({ ...form, mode, generation: tool && tool !== (form.generation.tool ?? 'image') ? defaultGeneration(tool) : form.generation })
                    setFormError('')
                  }}>
                    <optgroup label="作品采集">
                      <option value="both">关键词采集 → 图片生成</option>
                      <option value="collect">关键词采集</option>
                    </optgroup>
                    <optgroup label="创作工具">
                      {Object.entries(WORKFLOW_TOOLS).map(([tool, item]) => <option key={tool} value={tool}>{item.label}</option>)}
                    </optgroup>
                  </Select>
                </label>
              </div>
            </fieldset>
            <WorkflowScheduleFields kind={form.schedule} schedule={form.scheduleConfig} intervalUnit={form.intervalUnit} disabled={saving}
              onKind={(schedule) => setForm({ ...form, schedule, scheduleConfig: schedule === 'interval' && !form.scheduleConfig.intervalMinutes
                ? { ...form.scheduleConfig, intervalMinutes: form.intervalUnit } : form.scheduleConfig })}
              onChange={(scheduleConfig) => setForm({ ...form, scheduleConfig })}
              onUnit={(intervalUnit) => setForm({
                ...form, intervalUnit, scheduleConfig: {
                  ...form.scheduleConfig, intervalMinutes: ((form.scheduleConfig.intervalMinutes ?? form.intervalUnit) / form.intervalUnit) * intervalUnit,
                },
              })} />

            {settings.collection ? (
              <fieldset className="workflow-field-group" disabled={saving}>
                <legend>关键词采集</legend>
                <label className="field"><span className="field-label">采集关键词</span>
                  <input className="input" required maxLength={128} value={form.collection.keyword} onChange={(event) => setForm({ ...form, collection: { ...form.collection, keyword: event.target.value } })} />
                </label>
                <div className="grid-2">
                  <label className="field"><span className="field-label">平台</span>
                    <Select aria-label="平台" disabled={saving} value={form.collection.platform} onChange={(event) => setForm({ ...form, collection: { ...form.collection, platform: event.target.value } })}>
                      {Object.entries(PLATFORMS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                    </Select>
                  </label>
                  <label className="field"><span className="field-label">作品类型</span>
                    <Select aria-label="作品类型" disabled={saving} value={form.collection.contentType} onChange={(event) => setForm({ ...form, collection: { ...form.collection, contentType: event.target.value } })}>
                      <option value="video">短视频</option><option value="image">图文笔记</option>
                    </Select>
                  </label>
                </div>
                <div className="grid-3">
                  <label className="field"><span className="field-label">最大翻页</span>
                    <input className="input" type="number" min={1} max={30} required value={form.collection.pages || ''} onChange={(event) => setForm({ ...form, collection: { ...form.collection, pages: Number(event.target.value) } })} />
                  </label>
                  <label className="field"><span className="field-label">最多作品数</span>
                    <input className="input" type="number" min={1} max={Math.max(1, Math.min(500, form.collection.pages * 40))} required value={form.collection.limit || ''} onChange={(event) => setForm({ ...form, collection: { ...form.collection, limit: Number(event.target.value) } })} />
                  </label>
                  <label className="field"><span className="field-label">发布天数（0 为不限）</span>
                    <input className="input" type="number" min={0} max={365} required value={form.collection.days} onChange={(event) => setForm({ ...form, collection: { ...form.collection, days: Number(event.target.value) } })} />
                  </label>
                </div>
                {config && !config.collection.enabled ? <p className="help-text">运行采集前需在后台启用 TikHub 通道。</p> : null}
              </fieldset>
            ) : null}

            {settings.generation ? <WorkflowGenerationFields value={settings.generation} models={availableModels} assets={media.assets} products={media.products}
              modelsLoading={modelCatalog === null} modelError={modelError} onRetryModels={() => {
                setModelCatalog(null)
                setModelRetry((current) => current + 1)
              }}
              mediaLoading={mediaLoading} mediaError={mediaError} disabled={saving}
              onOpenReference={(index, label, trigger) => {
                referenceTrigger.current = trigger
                setReferencePicker({ index, label })
              }}
              onChange={(generation) => setForm({ ...form, generation })} /> : null}
            {form.mode === 'both' ? <p className="help-text">生成时参考本批次热度最高的 3 条作品标题。若采集没有结果，本轮跳过图片生成。</p> : null}

            <div className="workflow-form-summary">
              <label><input type="checkbox" checked={form.enabled} disabled={saving} onChange={(event) => setForm({ ...form, enabled: event.target.checked })} /> 保存后启用</label>
              <strong>{estimate === null ? '预估积分待确认' : `单次预估 ${estimate} 积分`}</strong>
            </div>
            {formError ? <p className="workflow-error" role="alert">{formError}</p> : null}
          </form>
        ) : null}
      </Modal>

      {referencePicker && settings.generation ? <WorkflowReferencePicker {...referencePicker}
        assets={media.assets} references={settings.generation.referenceIds ?? []}
        loading={mediaLoading} error={mediaError}
        onClose={() => setReferencePicker(null)} onSelect={selectReference} /> : null}

      <Modal open={Boolean(historyTarget)} title={`${historyTarget?.name ?? ''} · 运行记录`} wide onClose={() => setHistoryTarget(null)}>
        {historyError ? <EmptyState>
          <p role="alert">{historyError}</p>
          <button type="button" className="btn btn-outline" onClick={() => setHistoryRetry((count) => count + 1)}>重试加载</button>
        </EmptyState> : !history ? <EmptyState><span role="status">正在加载运行记录…</span></EmptyState>
          : !history.runs.length ? <EmptyState>尚无运行记录</EmptyState> : history.runs.map((run) => (
            <article key={run.id} className="workflow-history-item">
              <div className="workflow-card-heading">
                <strong>运行 #{run.id} · {run.trigger === 'schedule' ? '定时' : '手动'}</strong>
                <span className={`badge ${runBadge(run)}`}>{RUN_LABELS[run.status]}</span>
              </div>
              <p className="help-text">{formatRunDate(run.createdAt)} · {activeRun(run) ? runStage(run) : `已结算 ${run.creditsUsed} 积分`}</p>
              {run.errorMessage ? <p className="workflow-error">{runStage(run)} · {run.errorMessage}</p> : null}
              {run.collectionId || run.studioJobId || run.assetCount > 0 ? (
                <div className="workflow-history-links">
                  {run.collectionId ? <Link className="btn btn-outline btn-sm" to={`/collect?batch=${run.collectionId}`}>
                    查看采集批次{run.collectionCount > 0 ? `（${run.collectionCount} 条）` : ''}<ArrowRightIcon size={14} />
                  </Link> : null}
                  {run.studioJobId && run.status === 'succeeded' && (run.tool === 'clone_photo' || run.tool === 'clone_video')
                    ? <Link className="btn btn-outline btn-sm" to={`/clone/history/${run.tool === 'clone_photo' ? 'photo' : 'video'}`}>查看复刻记录<ArrowRightIcon size={14} /></Link>
                    : null}
                  {(history.assets[run.id] ?? []).map((asset, index) => (
                    <button key={asset.id} type="button" className="btn btn-outline btn-sm" onClick={() => {
                      setHistoryTarget(null)
                      onPreviewAsset(asset)
                    }}>查看{asset.kind === 'video' ? '视频' : asset.kind === 'markdown' ? '文章' : `图片 ${index + 1}`}</button>
                  ))}
                  {run.assetCount > 0 && !(history.assets[run.id]?.length) ? <span className="help-text">成品已从资产库移除</span> : null}
                </div>
              ) : null}
            </article>
          ))}
      </Modal>

      <ConfirmModal
        open={Boolean(confirmation)}
        title={confirmation?.action === 'delete' ? '删除流水线' : '立即运行流水线'}
        description={confirmation?.action === 'delete'
          ? `删除「${confirmation.row.name}」及其运行记录，已有采集批次与成品会保留。`
          : `运行「${confirmation?.row.name ?? ''}」预计需要 ${confirmation?.row.estimatedCredits ?? 0} 积分，实际费用按采集页数和生成结果结算。`}
        confirmText={busyId !== null ? '处理中…' : confirmation?.action === 'delete' ? '确认删除' : '开始运行'}
        danger={confirmation?.action === 'delete'}
        busy={busyId !== null}
        onCancel={() => setConfirmation(null)}
        onConfirm={() => void applyAction()}
      />
    </section>
  )
}
