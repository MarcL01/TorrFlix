import { Spinner } from '@heroui/react'
import { lazy, Suspense, useEffect } from 'react'
import { createBrowserRouter, Navigate, Outlet, RouterProvider, useLocation, useNavigate } from 'react-router'
import { ApiError } from '@/data/client'
import { useMe, useSetupStatus } from '@/data/hooks'
import { AppLayout } from '@/layouts/AppLayout'
import { LoginPage } from '@/pages/Auth'
import DownloadsPage from '@/pages/Downloads'
import HomePage from '@/pages/Home'
import ProfilesPage from '@/pages/Profiles'
import SearchPage from '@/pages/Search'
import SettingsPage from '@/pages/Settings'
import { SetupPage } from '@/pages/Setup'
import TitlePage from '@/pages/Title'
import WatchNowPage from '@/pages/WatchNow'

// media-chrome + Cast SDK glue are heavy — only load them when watching.
const WatchPage = lazy(() => import('@/pages/Watch'))

function FullscreenSpinner() {
  return (
    <div className="grid min-h-dvh place-items-center">
      <Spinner size="lg" color="accent" />
    </div>
  )
}

/** Gate: first run → /setup, no session → /login, no profile picked → /profiles (remembering where you were). */
function RequireAuth() {
  const loc = useLocation()
  const navigate = useNavigate()
  const setup = useSetupStatus()
  const me = useMe()

  useEffect(() => {
    const state = { from: loc.pathname + loc.search }
    const login = () => navigate('/login', { replace: true, state })
    const pick = () => navigate('/profiles', { replace: true, state })
    window.addEventListener('torrflix:unauthorized', login)
    window.addEventListener('torrflix:profile-required', pick)
    return () => {
      window.removeEventListener('torrflix:unauthorized', login)
      window.removeEventListener('torrflix:profile-required', pick)
    }
  }, [navigate, loc.pathname, loc.search])

  if (setup.isLoading || (me.isLoading && !setup.data?.authDisabled)) return <FullscreenSpinner />
  if (setup.data?.needsSetup) return <Navigate to="/setup" replace />
  if (!setup.data?.authDisabled && me.error instanceof ApiError && me.error.status === 401)
    return <Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />
  if (me.data && !me.data.profile && loc.pathname !== '/profiles')
    return <Navigate to="/profiles" replace state={{ from: loc.pathname + loc.search }} />
  return <Outlet />
}

function ScrollToTop() {
  const { pathname } = useLocation()
  useEffect(() => {
    window.scrollTo({ top: 0 })
  }, [pathname])
  return null
}

function Root() {
  return (
    <>
      <ScrollToTop />
      <Outlet />
    </>
  )
}

const router = createBrowserRouter([
  {
    element: <Root />,
    children: [
      { path: '/setup', element: <SetupPage /> },
      { path: '/login', element: <LoginPage /> },
      {
        element: <RequireAuth />,
        children: [
          { path: '/profiles', element: <ProfilesPage /> },
          {
            path: '/watch/:torrentId/:fileIndex',
            element: (
              <Suspense fallback={<FullscreenSpinner />}>
                <WatchPage />
              </Suspense>
            ),
          },
          {
            element: <AppLayout />,
            children: [
              { index: true, element: <HomePage /> },
              { path: '/search', element: <SearchPage /> },
              { path: '/title/:type/:id', element: <TitlePage /> },
              { path: '/watch-now', element: <WatchNowPage /> },
              { path: '/downloads', element: <DownloadsPage /> },
              { path: '/settings', element: <SettingsPage /> },
              { path: '*', element: <Navigate to="/" replace /> },
            ],
          },
        ],
      },
    ],
  },
])

export default function App() {
  return <RouterProvider router={router} />
}
