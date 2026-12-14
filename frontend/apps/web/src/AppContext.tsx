import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ApiError, api, getToken, setToken } from './api'
import type { PublicConfig, User } from './types'

type Toast = { id: number; message: string; type: 'default' | 'success' | 'error' }

type ToastContextValue = {
  toasts: Toast[]
  dismissToast: (id: number) => void
}

type AppContextValue = {
  user: User | null
  config: PublicConfig | null
  booting: boolean
  login: (token: string, user: User) => void
  logout: () => void
  refreshUser: () => Promise<User | null>
  refreshConfig: () => Promise<PublicConfig | null>
  toast: (message: string, type?: Toast['type']) => void
}

const AppContext = createContext<AppContextValue | null>(null)
const ToastContext = createContext<ToastContextValue | null>(null)

export function AppProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null)
  const [config, setConfig] = useState<PublicConfig | null>(null)
  const [booting, setBooting] = useState(true)
  const [toasts, setToasts] = useState<Toast[]>([])
  const seq = useRef(0)

  const toast = useCallback((message: string, type: Toast['type'] = 'default') => {
    const id = ++seq.current
    setToasts((current) => [...current.slice(-2), { id, message, type }])
    window.setTimeout(() => setToasts((current) => current.filter((t) => t.id !== id)), 3200)
  }, [])

  const refreshUser = useCallback(async () => {
    const token = getToken()
    if (!token) {
      setUser(null)
      return null
    }
    try {
      const fresh = await api<User>('/me')
      if (getToken() !== token) return null
      setUser(fresh)
      return fresh
    } catch (error) {
      if (getToken() === token && error instanceof ApiError && error.status === 401) {
        setToken(null)
        setUser(null)
      }
      return null
    }
  }, [])

  const refreshConfig = useCallback(async () => {
    try {
      const fresh = await api<PublicConfig>('/public/config', { cache: 'no-store' })
      setConfig(fresh)
      return fresh
    } catch {
      // The login screen remains usable with safe defaults if the API is restarting.
      return null
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    const boot = async () => {
      await Promise.all([refreshConfig(), getToken() ? refreshUser() : null])
      if (!cancelled) setBooting(false)
    }
    void boot()
    return () => {
      cancelled = true
    }
  }, [refreshConfig, refreshUser])

  useEffect(() => {
    const onUnauthorized = () => {
      setUser((current) => {
        if (current) {
          toast('登录状态已失效，请重新登录', 'error')
        }
        return null
      })
    }
    window.addEventListener('sparkstudio:unauthorized', onUnauthorized)
    return () => window.removeEventListener('sparkstudio:unauthorized', onUnauthorized)
  }, [toast])

  useEffect(() => {
    const site = config?.site
    if (!site?.name) return
    document.title = `${site.name} · AI 内容创作平台`
    const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (!icon) return
    icon.href = site.faviconUrl || '/favicon.svg'
  }, [config?.site.faviconUrl, config?.site.name])

  const login = useCallback((token: string, nextUser: User) => {
    setToken(token)
    setUser(nextUser)
  }, [])

  const logout = useCallback(() => {
    setToken(null)
    setUser(null)
  }, [])

  const dismissToast = useCallback((id: number) => {
    setToasts((current) => current.filter((t) => t.id !== id))
  }, [])

  const toastValue = useMemo(() => ({ toasts, dismissToast }), [dismissToast, toasts])

  const value = useMemo(
    () => ({
      user,
      config,
      booting,
      login,
      logout,
      refreshUser,
      refreshConfig,
      toast,
    }),
    [booting, config, login, logout, refreshConfig, refreshUser, toast, user],
  )

  return (
    <AppContext.Provider value={value}>
      <ToastContext.Provider value={toastValue}>{children}</ToastContext.Provider>
    </AppContext.Provider>
  )
}

export function useApp() {
  const value = useContext(AppContext)
  if (!value) throw new Error('useApp must be used inside AppProvider')
  return value
}

export function useToasts() {
  const value = useContext(ToastContext)
  if (!value) throw new Error('useToasts must be used inside AppProvider')
  return value
}
