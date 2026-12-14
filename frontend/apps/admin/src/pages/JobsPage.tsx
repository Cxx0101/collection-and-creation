import { useCallback, useEffect, useRef, useState } from 'react'
import { api, post } from '../api'
import { useAdmin } from '../AppContext'
import { Confirm, Empty, Modal } from '../components'
import { Select } from '../Select'
import type { JobOutputAsset, JobOutputData, JobRow } from '../types'

const STATUS_OPTIONS = [
  ['all', '全部状态'],
  ['queued', '排队中'],
  ['running', '运行中'],
  ['waiting_for_user', '待用户确认'],
  ['succeeded', '已完成'],
  ['failed', '失败(已退分)'],
  ['cancelled', '强制取消退分'],
] as const

const STATUS_MAP: Record<string, [string, string]> = {
  running: ['运行中', 'badge-accent'],
  queued: ['排队中', 'badge-warning'],
  waiting_for_user: ['待用户确认', 'badge-warning'],
  succeeded: ['已完成', 'badge-success'],
  failed: ['失败(已退分)', 'badge-danger'],
  cancelled: ['强制取消退分', 'badge'],
}

function recordValue(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null
}

function textValue(value: unknown) {
  if (typeof value === 'string') return value.trim()
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return ''
}

function outputKindLabel(kind: string) {
  if (kind === 'image') return '图片'
  if (kind === 'video') return '视频'
  if (kind === 'markdown') return 'Markdown 文档'
  return kind || '文件'
}

function JobOutputAssetPreview({
  asset,
  onOpenVideo,
}: {
  asset: JobOutputAsset
  onOpenVideo: (asset: JobOutputAsset) => void
}) {
  if (asset.kind === 'image') {
    return (
      <a className="job-output-preview" href={asset.url} target="_blank" rel="noreferrer" aria-label={`打开图片 ${asset.name}`}>
        <img src={asset.url} alt={asset.name} loading="lazy" />
      </a>
    )
  }
  if (asset.kind === 'video') {
    return (
      <div className="job-output-preview job-output-video-preview">
        <video src={asset.url} muted playsInline preload="metadata" />
        <button
          type="button"
          className="job-output-video-open"
          onClick={() => onOpenVideo(asset)}
          aria-label={`播放视频 ${asset.name}`}
        >
          <span aria-hidden="true">▶</span>
          播放视频
        </button>
      </div>
    )
  }
  const extension = asset.name.split('.').pop()?.toUpperCase() || 'FILE'
  return (
    <a className="job-output-preview job-output-document" href={asset.url} target="_blank" rel="noreferrer">
      <span>{extension}</span>
      <strong>{asset.name}</strong>
    </a>
  )
}

function AnalysisResultView({ result }: { result: Record<string, unknown> }) {
  const scenes = Array.isArray(result.scenes) ? result.scenes.map(recordValue).filter(Boolean) as Record<string, unknown>[] : []
  const copywriting = Array.isArray(result.copywriting)
    ? result.copywriting.map(textValue).filter(Boolean)
    : []
  const title = textValue(result.title) || textValue(result.sourceTitle)
  const summary = textValue(result.summary) || textValue(result.referenceText)
  const captionTitle = textValue(result.captionTitle)
  const captionBody = textValue(result.captionBody)
  const platform = textValue(result.platform)
  const mode = textValue(result.mode)

  if (!scenes.length && !summary && !copywriting.length && !captionTitle && !captionBody) {
    return null
  }

  return (
    <div className="job-result-summary">
      <div className="job-result-heading">
        <div>
          <span className="job-output-eyebrow">制作数据</span>
          <h4>{title || '解析结果'}</h4>
        </div>
        <div className="job-result-tags">
          {platform ? <span className="badge">{platform}</span> : null}
          {mode ? <span className="badge">{mode === 'video' ? '视频方案' : '图文方案'}</span> : null}
          {scenes.length ? <span className="badge badge-success">{scenes.length} 个镜头/页面</span> : null}
        </div>
      </div>
      {summary ? <p className="job-result-summary-text">{summary}</p> : null}
      {captionTitle || captionBody ? (
        <div className="job-result-copy">
          {captionTitle ? <strong>{captionTitle}</strong> : null}
          {captionBody ? <p>{captionBody}</p> : null}
        </div>
      ) : null}
      {scenes.length ? (
        <div className="job-result-scenes">
          {scenes.map((scene, index) => {
            const sceneTitle = textValue(scene.title) || `第 ${index + 1} 镜`
            const time = textValue(scene.time)
            const description = textValue(scene.description)
            const prompt = textValue(scene.prompt)
            const frameURL = textValue(scene.sourceFrameUrl)
            const details = [
              ['运镜', textValue(scene.camera)],
              ['排版', textValue(scene.layout)],
              ['光影', textValue(scene.lighting)],
              ['画面文字', textValue(scene.onscreenText)],
            ].filter(([, value]) => value)
            return (
              <article className="job-result-scene" key={`${index}-${sceneTitle}`}>
                {frameURL ? (
                  <a href={frameURL} target="_blank" rel="noreferrer" className="job-result-frame" aria-label={`查看${sceneTitle}原片关键帧`}>
                    <img src={frameURL} alt={`${sceneTitle}原片关键帧`} loading="lazy" />
                  </a>
                ) : (
                  <div className="job-result-frame job-result-frame-empty">{String(index + 1).padStart(2, '0')}</div>
                )}
                <div className="job-result-scene-body">
                  <div className="job-result-scene-head">
                    <strong>{sceneTitle}</strong>
                    {time ? <span className="tabular">{time}</span> : null}
                  </div>
                  {description ? <p>{description}</p> : null}
                  {details.length ? (
                    <div className="job-result-detail-row">
                      {details.map(([label, value]) => (
                        <span key={label}><b>{label}</b>{value}</span>
                      ))}
                    </div>
                  ) : null}
                  {prompt ? (
                    <details className="job-result-prompt">
                      <summary>查看镜头提示词</summary>
                      <pre>{prompt}</pre>
                    </details>
                  ) : null}
                </div>
              </article>
            )
          })}
        </div>
      ) : null}
      {copywriting.length ? (
        <div className="job-result-copywriting">
          <span className="job-output-eyebrow">文案输出</span>
          <ol>
            {copywriting.map((item, index) => <li key={`${index}-${item}`}>{item}</li>)}
          </ol>
        </div>
      ) : null}
    </div>
  )
}

export default function JobsPage() {
  const { toast } = useAdmin()
  const [jobs, setJobs] = useState<JobRow[]>([])
  const [status, setStatus] = useState('all')
  const [busyId, setBusyId] = useState<number | null>(null)
  const [inspect, setInspect] = useState<JobRow | null>(null)
  const [errorRow, setErrorRow] = useState<JobRow | null>(null)
  const [outputRow, setOutputRow] = useState<JobRow | null>(null)
  const [outputData, setOutputData] = useState<JobOutputData | null>(null)
  const [outputLoading, setOutputLoading] = useState(false)
  const [outputError, setOutputError] = useState('')
  const [videoAsset, setVideoAsset] = useState<JobOutputAsset | null>(null)
  const [cancelTarget, setCancelTarget] = useState<JobRow | null>(null)
  const [loading, setLoading] = useState(true)
  const outputRequest = useRef(0)

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true)
    try {
      const query = status === 'all' ? '' : `?status=${status}`
      const data = await api<JobRow[]>(`/admin/jobs${query}`, signal ? { signal } : undefined)
      if (!signal?.aborted) setJobs(data)
    } catch (error) {
      if (signal?.aborted) return
      toast(error instanceof Error ? error.message : '任务列表加载失败', 'error')
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [status, toast])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const cancel = (row: JobRow) => {
    setCancelTarget(row)
  }

  const confirmCancel = async () => {
    if (!cancelTarget || busyId !== null) return
    const row = cancelTarget
    setBusyId(row.job.id)
    try {
      await post(`/admin/jobs/${row.job.id}/cancel`)
      setJobs((current) =>
        current.map((item) =>
          item.job.id === row.job.id
            ? { ...item, job: { ...item.job, status: 'cancelled', creditsSettled: false } }
            : item,
        ),
      )
      setCancelTarget(null)
      toast('任务已取消，冻结积分已全额退回', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '取消任务失败', 'error')
    } finally {
      setBusyId(null)
    }
  }

  const openOutputs = async (row: JobRow) => {
    const request = ++outputRequest.current
    setOutputRow(row)
    setOutputData(null)
    setOutputError('')
    setOutputLoading(true)
    try {
      const data = await api<JobOutputData>(`/admin/jobs/${row.job.id}/outputs`)
      if (request !== outputRequest.current) return
      setOutputData(data)
    } catch (error) {
      if (request !== outputRequest.current) return
      setOutputError(error instanceof Error ? error.message : '任务制作数据加载失败')
    } finally {
      if (request === outputRequest.current) setOutputLoading(false)
    }
  }

  const closeOutputs = () => {
    outputRequest.current += 1
    setOutputRow(null)
    setOutputData(null)
    setOutputError('')
    setOutputLoading(false)
    setVideoAsset(null)
  }

  return (
    <section className="view-section active">
      <div className="page-head">
        <div>
          <h1 className="page-title">全站任务与积分退费监控</h1>
          <p className="page-sub">审计全站用户异步队列运行态；遇到三方上游卡死任务支持强制取消并原路全额退还冻结积分。</p>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
          <Select className="select" aria-label="按任务状态筛选" style={{ width: 190, height: 40 }} value={status} onChange={(event) => setStatus(event.target.value)}>
            {STATUS_OPTIONS.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </Select>
          <button type="button" className="btn btn-outline" onClick={() => void load()} disabled={loading}>
            {loading ? '刷新中…' : '刷新'}
          </button>
        </div>
      </div>

      <div className="card">
        {loading && !jobs.length ? (
          <Empty>正在加载任务队列…</Empty>
        ) : jobs.length ? (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>任务 ID</th>
                  <th>所属用户</th>
                  <th>任务名称</th>
                  <th>调用来源</th>
                  <th>预冻结 / 实扣</th>
                  <th>状态</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((row) => {
                  const badge = STATUS_MAP[row.job.status] || [row.job.status, 'badge']
                  const refundable = ['running', 'queued', 'waiting_for_user'].includes(row.job.status)
                  const settled = row.job.creditsSettled ? row.job.creditsCharged : 0
                  return (
                    <tr key={row.job.id}>
                      <td className="tabular">
                        <code>#{row.job.id}</code>
                      </td>
                      <td className="tabular">{row.user?.phone || `用户 #${row.job.ownerUserId}`}</td>
                      <td>
                        <strong>{row.job.toolName}</strong>
                        <div className="help-text">{new Date(row.job.createdAt).toLocaleString()}</div>
                      </td>
                      <td>
                        {row.job.modelSource === 'custom'
                          ? '用户自有接口(0积分)'
                          : row.job.modelLabel || row.job.modelId || '平台接口'}
                      </td>
                      <td className="tabular">
                        冻 {row.job.creditsCharged} / 扣 {settled}
                      </td>
                      <td>
                        <span className={`badge ${badge[1]}`}>{badge[0]}</span>
                        {row.job.errorMessage ? (
                          <div className="job-error-brief" title={row.job.errorMessage}>{row.job.errorMessage}</div>
                        ) : null}
                      </td>
                      <td>
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                          <button type="button" className="btn btn-outline btn-sm" onClick={() => setInspect(row)}>
                            载荷与流水
                          </button>
                          {row.job.errorMessage ? (
                            <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setErrorRow(row)}>
                              失败原因
                            </button>
                          ) : null}
                          {row.job.status === 'succeeded' || row.job.resultCount > 0 ? (
                            <button type="button" className="btn btn-outline btn-sm" onClick={() => void openOutputs(row)}>
                              查看制作数据
                            </button>
                          ) : null}
                          {refundable ? (
                            <button
                              type="button"
                              className="btn btn-danger-outline btn-sm"
                              onClick={() => void cancel(row)}
                              disabled={busyId === row.job.id}
                            >
                              {busyId === row.job.id ? '取消中…' : '强制取消并退分'}
                            </button>
                          ) : null}
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <Empty>当前筛选下没有任务。</Empty>
        )}
      </div>

      <Modal
        open={Boolean(inspect)}
        title={`任务详情与账本快照 · #${inspect?.job.id ?? ''}`}
        onClose={() => setInspect(null)}
        footer={
          <button type="button" className="btn btn-outline" onClick={() => setInspect(null)}>
            关闭
          </button>
        }
      >
        {inspect ? (
          <>
            <div className="help-text">
              发起账号：<strong>{inspect.user?.phone || `用户 #${inspect.job.ownerUserId}`}</strong> · 模型来源：
              {inspect.job.modelSource === 'custom' ? '用户自有接口（0 积分）' : inspect.job.modelLabel || '平台接口'}
            </div>
            {inspect.job.errorMessage ? (
              <div className="job-output-error">
                <strong>失败原因</strong>
                <p>{inspect.job.errorMessage}</p>
              </div>
            ) : null}
            <pre
              style={{
                margin: 0,
                padding: 14,
                background: '#18181B',
                color: '#F4F4F5',
                borderRadius: 10,
                fontSize: 12,
                lineHeight: 1.65,
                overflowX: 'auto',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-word',
              }}
            >
              {JSON.stringify(
                {
                  job_id: inspect.job.id,
                  tool: inspect.job.tool,
                  tool_name: inspect.job.toolName,
                  status: inspect.job.status,
                  prompt: inspect.job.prompt,
                  params: inspect.job.params,
                  model: inspect.job.modelId,
                  frozen_credits: inspect.job.creditsCharged,
                  settled: inspect.job.creditsSettled,
                  result_count: inspect.job.resultCount,
                  error_message: inspect.job.errorMessage,
                  idempotency_key: `idem_${inspect.job.id}`,
                },
                null,
                2,
              )}
            </pre>
          </>
        ) : null}
      </Modal>

      <Modal
        open={Boolean(errorRow)}
        title={`失败原因 · #${errorRow?.job.id ?? ''}`}
        onClose={() => setErrorRow(null)}
        footer={
          <button type="button" className="btn btn-outline" onClick={() => setErrorRow(null)}>
            关闭
          </button>
        }
      >
        {errorRow ? (
          <>
            <div className="help-text">
              任务：<strong>{errorRow.job.toolName || errorRow.job.tool}</strong> · 用户：
              <strong>{errorRow.user?.phone || `用户 #${errorRow.job.ownerUserId}`}</strong> · 时间：
              {new Date(errorRow.job.createdAt).toLocaleString()}
            </div>
            <div className="job-output-error">
              <strong>任务失败原因</strong>
              <p>{errorRow.job.errorMessage || '该任务没有记录具体错误信息。'}</p>
            </div>
            <div className="help-text">该任务已按规则退回冻结积分，可继续查看载荷与流水核对扣费记录。</div>
            <div>
              <button
                type="button"
                className="btn btn-outline btn-sm"
                onClick={() => {
                  const row = errorRow
                  setErrorRow(null)
                  setInspect(row)
                }}
              >
                查看载荷与流水
              </button>
            </div>
          </>
        ) : null}
      </Modal>

      <Modal
        open={Boolean(outputRow)}
        title={`任务制作数据 · #${outputRow?.job.id ?? ''}`}
        onClose={closeOutputs}
        wide
        footer={
          <button type="button" className="btn btn-outline" onClick={closeOutputs}>
            关闭
          </button>
        }
      >
        {outputLoading ? (
          <div className="job-output-loading" role="status">
            <span className="job-output-spinner" />
            正在读取制作数据…
          </div>
        ) : outputError ? (
          <div className="job-output-load-error" role="alert">
            <strong>制作数据加载失败</strong>
            <p>{outputError}</p>
            <button type="button" className="btn btn-outline btn-sm" onClick={() => outputRow && void openOutputs(outputRow)}>
              重新加载
            </button>
          </div>
        ) : outputData ? (
          <>
            <div className="job-output-meta">
              <div><span>任务</span><strong>{outputData.job.toolName}</strong></div>
              <div><span>用户</span><strong>{outputData.user?.phone || `用户 #${outputData.job.ownerUserId}`}</strong></div>
              <div><span>模型</span><strong>{outputData.job.modelSource === 'custom' ? '用户自有接口' : outputData.job.modelLabel || outputData.job.modelId || '平台接口'}</strong></div>
              <div>
                <span>完成时间</span>
                <strong>{outputData.job.completedAt ? new Date(outputData.job.completedAt).toLocaleString() : new Date(outputData.job.createdAt).toLocaleString()}</strong>
              </div>
            </div>

            {outputData.job.errorMessage ? (
              <div className="job-output-error">
                <strong>任务错误详情</strong>
                <p>{outputData.job.errorMessage}</p>
              </div>
            ) : null}

            <section className="job-output-section">
              <div className="job-output-section-head">
                <div>
                  <span className="job-output-eyebrow">文件产物</span>
                  <h4>生成结果</h4>
                </div>
                <span className="badge">{outputData.assets.length} 个文件</span>
              </div>
              {outputData.assets.length ? (
                <div className="job-output-grid">
                  {outputData.assets.map((asset) => (
                    <article className="job-output-card" key={asset.id}>
                      <JobOutputAssetPreview asset={asset} onOpenVideo={setVideoAsset} />
                      <div className="job-output-card-body">
                        <strong title={asset.name}>{asset.name}</strong>
                        <span>{outputKindLabel(asset.kind)} · {asset.size || '大小未知'}</span>
                        {asset.kind === 'video' ? (
                          <div className="job-output-card-actions">
                            <button type="button" onClick={() => setVideoAsset(asset)}>播放视频 →</button>
                            <a href={asset.url} target="_blank" rel="noreferrer">打开原文件 →</a>
                          </div>
                        ) : (
                          <a href={asset.url} target="_blank" rel="noreferrer">打开原文件 →</a>
                        )}
                      </div>
                    </article>
                  ))}
                </div>
              ) : (
                <div className="job-output-empty">该任务没有生成图片、视频或文档文件。</div>
              )}
              <Confirm
        open={Boolean(cancelTarget)}
        title={`强制取消任务 #${cancelTarget?.job.id ?? ''}`}
        description="确认强制取消该任务？后台执行会被立即中止，预冻结积分将原路全额退回给用户。"
        confirmText="确认取消并退分"
        danger
        onCancel={() => setCancelTarget(null)}
        onConfirm={() => void confirmCancel()}
      />
    </section>

            {(() => {
              const result = recordValue(outputData.params?.result)
              if (!result) {
                return (
                  <section className="job-output-section">
                    <div className="job-output-section-head">
                      <div>
                        <span className="job-output-eyebrow">结构化数据</span>
                        <h4>制作结果数据</h4>
                      </div>
                    </div>
                    <div className="job-output-empty">该任务没有额外的结构化结果数据。</div>
                    <Confirm
        open={Boolean(cancelTarget)}
        title={`强制取消任务 #${cancelTarget?.job.id ?? ''}`}
        description="确认强制取消该任务？后台执行会被立即中止，预冻结积分将原路全额退回给用户。"
        confirmText="确认取消并退分"
        danger
        onCancel={() => setCancelTarget(null)}
        onConfirm={() => void confirmCancel()}
      />
    </section>
                )
              }
              return (
                <section className="job-output-section">
                  <div className="job-output-section-head">
                    <div>
                      <span className="job-output-eyebrow">结构化数据</span>
                      <h4>制作结果数据</h4>
                    </div>
                  </div>
                  {outputData.job.tool === 'clone_analyze' ? <AnalysisResultView result={result} /> : null}
                  <details className="job-output-raw">
                    <summary>查看完整结果 JSON</summary>
                    <pre>{JSON.stringify(result, null, 2)}</pre>
                  </details>
                  <Confirm
        open={Boolean(cancelTarget)}
        title={`强制取消任务 #${cancelTarget?.job.id ?? ''}`}
        description="确认强制取消该任务？后台执行会被立即中止，预冻结积分将原路全额退回给用户。"
        confirmText="确认取消并退分"
        danger
        onCancel={() => setCancelTarget(null)}
        onConfirm={() => void confirmCancel()}
      />
    </section>
              )
            })()}
          </>
        ) : null}
      </Modal>

      <Modal
        open={Boolean(videoAsset)}
        title={`视频播放 · ${videoAsset?.name ?? ''}`}
        onClose={() => setVideoAsset(null)}
        wide
        footer={
          <>
            {videoAsset ? (
              <a className="btn btn-outline" href={videoAsset.url} target="_blank" rel="noreferrer">
                打开原文件
              </a>
            ) : null}
            <button type="button" className="btn btn-primary" onClick={() => setVideoAsset(null)}>
              关闭
            </button>
          </>
        }
      >
        <div className="job-output-player">
          {videoAsset ? (
            <video
              key={videoAsset.id}
              src={videoAsset.url}
              controls
              autoPlay
              playsInline
              preload="metadata"
            />
          ) : null}
        </div>
      </Modal>
      <Confirm
        open={Boolean(cancelTarget)}
        title={`强制取消任务 #${cancelTarget?.job.id ?? ''}`}
        description="确认强制取消该任务？后台执行会被立即中止，预冻结积分将原路全额退回给用户。"
        confirmText="确认取消并退分"
        danger
        onCancel={() => setCancelTarget(null)}
        onConfirm={() => void confirmCancel()}
      />
    </section>
  )
}
