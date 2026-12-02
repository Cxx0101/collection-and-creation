import { lazy, Suspense, useEffect, type ReactNode } from 'react'
import { Navigate, Outlet, Route, Routes, useLocation, useOutletContext } from 'react-router-dom'
import { AppProvider, useApp } from './AppContext'
import { LoadingScreen, ToastHost } from './components'
import AppLayout from './layout/AppLayout'
import GuestLayout from './layout/GuestLayout'
import AuthPage from './pages/AuthPage'
import HomePage from './pages/HomePage'
import { loginDestination } from './loginDestination'

const CloneHistoryPage = lazy(() => import('./pages/CloneHistory'))
const ClonePage = lazy(() => import('./pages/ClonePage'))
const CollectPage = lazy(() => import('./pages/CollectPage'))
const CreditsPage = lazy(() => import('./pages/CreditsPage'))
const InspirationPage = lazy(() => import('./pages/InspirationPage').then((module) => ({ default: module.InspirationPage })))
const InspirationDetailPage = lazy(() => import('./pages/InspirationPage').then((module) => ({ default: module.InspirationDetailPage })))
const StudioEntry = lazy(() => import('./pages/InspirationPage').then((module) => ({ default: module.StudioEntry })))
const LibraryPage = lazy(() => import('./pages/LibraryPage'))
const ProfilePage = lazy(() => import('./pages/ProfilePage'))

function AuthGuard() {
  const { user } = useApp()
  const location = useLocation()
  const context = useOutletContext()

  if (!user) {
    return (
      <Navigate
        to="/login"
        replace
        state={{ from: location.pathname + location.search + location.hash, returnState: location.state }}
      />
    )
  }
  return <Outlet context={context} />
}

function Workspace() {
  const { user, booting } = useApp()
  if (booting) return <LoadingScreen />
  return user ? <AppLayout /> : <GuestLayout><Outlet /></GuestLayout>
}

function GuestOnly({ children }: { children: ReactNode }) {
  const { user, booting } = useApp()
  const location = useLocation()
  if (booting) return <LoadingScreen />
  if (user) {
    const destination = loginDestination(location.state)
    return <Navigate to={destination.path} state={destination.state} replace />
  }
  return <>{children}</>
}

function NotFound() {
  return (
    <section className="view-section active" style={{ minHeight: '60vh', display: 'grid', placeItems: 'center', textAlign: 'center' }}>
      <div>
        <span className="badge badge-accent">404</span>
        <h1 className="page-title" style={{ marginTop: 12 }}>
          页面不存在
        </h1>
        <p className="page-sub">你访问的页面可能已移动，返回灵感广场继续创作。</p>
          <a className="btn btn-primary" href="/inspiration" style={{ marginTop: 16 }}>
          返回灵感广场
        </a>
      </div>
    </section>
  )
}

function AppRoutes() {
  const location = useLocation()

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'auto' })
  }, [location.pathname])

  return (
    <Suspense fallback={<LoadingScreen />}>
      <Routes>
        <Route
          path="/login"
          element={
            <GuestOnly>
              <AuthPage mode="login" />
            </GuestOnly>
          }
        />
        <Route
          path="/register"
          element={
            <GuestOnly>
              <AuthPage mode="register" />
            </GuestOnly>
          }
        />

        <Route element={<Workspace />}>
          <Route index element={<HomePage />} />
          <Route path="inspiration" element={<InspirationPage />} />
          <Route path="inspiration/:id" element={<InspirationDetailPage />} />
          <Route element={<AuthGuard />}>
            <Route path="collect" element={<CollectPage />} />
            <Route path="studio" element={<StudioEntry />} />
            <Route path="clone" element={<ClonePage />} />
            <Route path="clone/history/:mode?" element={<CloneHistoryPage />} />
            <Route path="library" element={<LibraryPage />} />
            <Route path="credits" element={<CreditsPage />} />
            <Route path="profile" element={<ProfilePage />} />
          </Route>
          <Route path="*" element={<NotFound />} />
        </Route>
      </Routes>
      <ToastHost />
    </Suspense>
  )
}

export default function App() {
  return (
    <AppProvider>
      <AppRoutes />
    </AppProvider>
  )
}
