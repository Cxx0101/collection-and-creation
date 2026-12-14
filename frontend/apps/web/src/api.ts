const TOKEN_KEY = 'sparkstudio_web_token'

export function getToken() {
  return localStorage.getItem(TOKEN_KEY)
}

export function setToken(token: string | null) {
  if (token) localStorage.setItem(TOKEN_KEY, token)
  else localStorage.removeItem(TOKEN_KEY)
}

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

function responseErrorMessage(raw: string, status: number) {
  const text = raw.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim()
  return text ? text.slice(0, 800) : `请求失败（${status}）`
}

export async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers = new Headers(options.headers)
  const token = getToken()
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (!(options.body instanceof FormData)) {
    headers.set('Content-Type', 'application/json')
  }
  let res: Response
  try {
    res = await fetch(`/api/v1${path}`, { ...options, headers })
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error)
    throw new ApiError(`无法连接服务器：${detail}`, 0)
  }
  const raw = await res.text()
  let payload: { code?: number; message?: string; data?: T } | null = null
  try {
    payload = raw ? JSON.parse(raw) : null
  } catch {
    payload = null
  }
  if (!res.ok || !payload || payload.code !== 0) {
    if (res.status === 401 && token && !path.startsWith('/auth/') && getToken() === token) {
      setToken(null)
      window.dispatchEvent(new CustomEvent('sparkstudio:unauthorized'))
    }
    throw new ApiError(payload?.message || responseErrorMessage(raw, res.status), res.status)
  }
  return payload.data as T
}

export const post = <T>(path: string, body?: unknown) =>
  api<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) })

export const put = <T>(path: string, body: unknown) =>
  api<T>(path, { method: 'PUT', body: JSON.stringify(body) })

export const patch = <T>(path: string, body: unknown) =>
  api<T>(path, { method: 'PATCH', body: JSON.stringify(body) })

export const del = <T>(path: string) => api<T>(path, { method: 'DELETE' })
