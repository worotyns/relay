import { lazy, Suspense, useEffect } from 'react'
import { Navigate, Outlet, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { AuthProvider, useAuth } from './AuthContext'
import { UIProvider, useUI } from './UIContext'
import { VaultProvider } from './VaultContext'
import { Header } from '../components/Header'
import { flushOutbox } from '../lib/outbox'
import { getLastSpace } from '../lib/preferences'
import { startEventStream } from '../lib/sse'
import { useShortcuts } from '../lib/useShortcuts'
import { AllActivityPage } from '../pages/AllActivityPage'
import { HomeRedirect } from '../pages/HomeRedirect'
import { LoginPage } from '../pages/LoginPage'
import { StreamPage } from '../pages/StreamPage'
import { VerifyPage } from '../pages/VerifyPage'

const VaultPage = lazy(() =>
  import('../pages/VaultPage').then((module) => ({ default: module.VaultPage })),
)
const SettingsPage = lazy(() =>
  import('../pages/SettingsPage').then((module) => ({ default: module.SettingsPage })),
)
const ThreadPage = lazy(() =>
  import('../pages/ThreadPage').then((module) => ({ default: module.ThreadPage })),
)
const ArtifactsPage = lazy(() =>
  import('../pages/ArtifactsPage').then((module) => ({ default: module.ArtifactsPage })),
)
const ArtifactEditorPage = lazy(() =>
  import('../pages/ArtifactEditorPage').then((module) => ({ default: module.ArtifactEditorPage })),
)
const CollectionsPage = lazy(() =>
  import('../pages/CollectionsPage').then((module) => ({ default: module.CollectionsPage })),
)
const CollectionPage = lazy(() =>
  import('../pages/CollectionPage').then((module) => ({ default: module.CollectionPage })),
)

export function App() {
  return (
    <AuthProvider>
      <VaultProvider>
        <UIProvider>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route path="/auth/verify" element={<VerifyPage />} />
            <Route element={<AppShell />}>
              <Route path="/" element={<HomeRedirect />} />
              <Route path="/all" element={<AllActivityPage />} />
              <Route path="/s/:slug" element={<StreamPage />} />
              <Route
                path="/s/:slug/collections"
                element={
                  <Suspense fallback={<div className="empty-state">loading collections…</div>}>
                    <CollectionsPage />
                  </Suspense>
                }
              />
              <Route
                path="/s/:slug/collections/:collection"
                element={
                  <Suspense fallback={<div className="empty-state">loading collection…</div>}>
                    <CollectionPage />
                  </Suspense>
                }
              />
              <Route
                path="/s/:slug/p/:postId"
                element={
                  <Suspense fallback={<div className="empty-state">loading thread…</div>}>
                    <ThreadPage />
                  </Suspense>
                }
              />
              <Route
                path="/s/:slug/vault"
                element={
                  <Suspense fallback={<div className="empty-state">loading vault…</div>}>
                    <VaultPage />
                  </Suspense>
                }
              />
              <Route
                path="/s/:slug/artifacts"
                element={
                  <Suspense fallback={<div className="empty-state">loading artifacts…</div>}>
                    <ArtifactsPage />
                  </Suspense>
                }
              />
              <Route
                path="/s/:slug/artifacts/:artifactSlug"
                element={
                  <Suspense fallback={<div className="empty-state">loading artifact…</div>}>
                    <ArtifactEditorPage />
                  </Suspense>
                }
              />
              <Route
                path="/settings"
                element={
                  <Suspense fallback={<div className="empty-state">loading settings…</div>}>
                    <SettingsPage />
                  </Suspense>
                }
              />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Route>
          </Routes>
        </UIProvider>
      </VaultProvider>
    </AuthProvider>
  )
}

function AppShell() {
  const { me, loading, spaces } = useAuth()
  const { openPalette, openHelp, openMembers, toast } = useUI()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const location = useLocation()
  const targetSpace = () => {
    const match = location.pathname.match(/^\/s\/([^/]+)/)
    const current = match ? spaces.find((s) => s.slug === match[1]) : undefined
    return current ?? spaces.find((s) => s.slug === getLastSpace()) ?? spaces[0]
  }
  const openSpacePath = (suffix: string) => () => {
    const target = targetSpace()
    if (!target) {
      toast('Create or join a Space first.')
      return
    }
    navigate(`/s/${target.slug}/${suffix}`)
  }
  const { pendingG } = useShortcuts({
    onPalette: () => openPalette('root'),
    onHelp: openHelp,
    onSpaces: () => openPalette('spaces'),
    onAll: () => navigate('/all'),
    onVault: openSpacePath('vault'),
    onSettings: () => navigate('/settings'),
    onArtifacts: openSpacePath('artifacts'),
    onCollections: openSpacePath('collections'),
    onAgents: () => navigate('/settings#agents'),
    onMembers: () => {
      const target = targetSpace()
      if (!target) {
        toast('Create or join a Space first.')
        return
      }
      if (!me?.user.is_instance_admin && target.role !== 'admin') {
        toast('Only a Space admin can manage members.')
        return
      }
      openMembers(target.slug)
    },
    onNext: () => window.dispatchEvent(new CustomEvent('relay:next')),
    onPrev: () => window.dispatchEvent(new CustomEvent('relay:prev')),
    onOpen: () => window.dispatchEvent(new CustomEvent('relay:open')),
    onReply: () => window.dispatchEvent(new CustomEvent('relay:reply')),
    onCompose: () => window.dispatchEvent(new CustomEvent('relay:compose')),
    onFilter: () => window.dispatchEvent(new CustomEvent('relay:filter')),
    onEscape: () => window.dispatchEvent(new CustomEvent('relay:escape')),
  })

  useEffect(() => {
    if (!me) return
    const stop = startEventStream(queryClient)
    return stop
  }, [me?.user.id, queryClient])

  useEffect(() => {
    if (!me) return
    const flush = () => {
      if (typeof navigator !== 'undefined' && navigator.onLine === false) return
      void flushOutbox()
        .then((result) => {
          if (result.posted > 0) {
            void queryClient.invalidateQueries({ queryKey: ['posts'] })
          }
        })
        .catch(() => undefined)
    }
    flush()
    const timer = setInterval(flush, 30_000)
    window.addEventListener('online', flush)
    return () => {
      clearInterval(timer)
      window.removeEventListener('online', flush)
    }
  }, [me?.user.id, queryClient])

  if (loading) {
    return (
      <div className="auth-wrap">
        <div className="auth-panel">
          <div className="auth-wordmark">
            relay<span className="text-purple">.</span>
          </div>
          <p className="auth-tagline">connecting…</p>
        </div>
      </div>
    )
  }

  if (!me) {
    return <Navigate to="/login" replace state={{ from: location.pathname }} />
  }

  return (
    <>
      <Header />
      <main className="app-main">
        <Outlet />
      </main>
      {pendingG && (
        <div className="g-hint" role="status">
          <kbd className="kbd">g</kbd> s / a / v…
        </div>
      )}
    </>
  )
}
