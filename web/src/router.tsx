import { useEffect } from 'react'
import { createBrowserRouter, Navigate, Outlet, useMatch } from 'react-router'
import { useStatus } from './api/hooks'
import { Permission } from './api/types'
import { AuthProvider, RequirePermission } from './auth/AuthProvider'
import { Layout } from './components/layout/Layout'
import { ActivityPage } from './pages/admin/activity/ActivityPage'
import { BlocklistPage } from './pages/admin/activity/BlocklistPage'
import { ConversionsPage } from './pages/admin/activity/ConversionsPage'
import { HistoryPage } from './pages/admin/activity/HistoryPage'
import { ImportPage } from './pages/admin/activity/ImportPage'
import { ImportReviewPage } from './pages/admin/activity/ImportReviewPage'
import { QueuePage } from './pages/admin/activity/QueuePage'
import { WantedPage } from './pages/admin/activity/WantedPage'
import { AboutSettingsPage } from './pages/admin/settings/AboutSettingsPage'
import { AcquisitionSettingsPage } from './pages/admin/settings/AcquisitionSettingsPage'
import { DownloadClientsPage } from './pages/admin/settings/DownloadClientsPage'
import { GeneralSettingsPage } from './pages/admin/settings/GeneralSettingsPage'
import { IndexersPage } from './pages/admin/settings/IndexersPage'
import { JobsPage } from './pages/admin/settings/JobsPage'
import { MediaManagementPage } from './pages/admin/settings/MediaManagementPage'
import { MetadataSettingsPage } from './pages/admin/settings/MetadataSettingsPage'
import { NotificationsSettingsPage } from './pages/admin/settings/NotificationsSettingsPage'
import { PlexSettingsPage } from './pages/admin/settings/PlexSettingsPage'
import { ProfilesPage } from './pages/admin/settings/ProfilesPage'
import { ProwlarrSettingsPage } from './pages/admin/settings/ProwlarrSettingsPage'
import { SettingsPage } from './pages/admin/settings/SettingsPage'
import { UserPage } from './pages/admin/users/UserPage'
import { UsersPage } from './pages/admin/users/UsersPage'
import { LibraryBookRedirect } from './pages/admin/LibraryBookRedirect'
import { AuthorPage } from './pages/AuthorPage'
import { BookPage } from './pages/BookPage'
import { DiscoverPage } from './pages/DiscoverPage'
import { DiscoverSubjectPage } from './pages/DiscoverSubjectPage'
import { DiscoverTrendingPage } from './pages/DiscoverTrendingPage'
import { DiscoverComicsPage } from './pages/DiscoverComicsPage'
import { DiscoverSeriesPage } from './pages/DiscoverSeriesPage'
import { ListenPage } from './pages/ListenPage'
import { LibraryPage } from './pages/LibraryPage'
import { LoginPage } from './pages/LoginPage'
import { NotFoundPage } from './pages/NotFoundPage'
import { ProfilePage } from './pages/ProfilePage'
import { RequestsPage } from './pages/RequestsPage'
import { SearchPage } from './pages/SearchPage'
import { SeriesPage } from './pages/SeriesPage'
import { SetupPage } from './pages/SetupPage'
import { WatchlistPage } from './pages/WatchlistPage'
import { UnboundPage } from './pages/UnboundPage'

function Root() {
  const status = useStatus().data
  const appTitle = status?.appTitle
  const onSetup = useMatch('/setup')
  useEffect(() => {
    if (appTitle) document.title = appTitle
  }, [appTitle])
  if (status?.auth.setupRequired && !onSetup) return <Navigate to="/setup" replace />
  return <Outlet />
}

export const router = createBrowserRouter(
  [
    {
      element: <Root />,
      children: [
        { path: 'login', element: <LoginPage /> },
        { path: 'setup', element: <SetupPage /> },
        {
          element: (
            <AuthProvider>
              <Layout />
            </AuthProvider>
          ),
          children: [
            { index: true, element: <DiscoverPage /> },
            { path: 'discover/trending', element: <DiscoverTrendingPage /> },
            { path: 'discover/subject/:subject', element: <DiscoverSubjectPage /> },
            { path: 'discover/comics', element: <DiscoverComicsPage /> },
            { path: 'discover/series', element: <DiscoverSeriesPage /> },
            { path: 'listen/:mediaId', element: <ListenPage /> },
            { path: 'search', element: <SearchPage /> },
            { path: 'book/:foreignId', element: <BookPage /> },
            { path: 'author/:foreignId', element: <AuthorPage /> },
            { path: 'series/:foreignId', element: <SeriesPage /> },
            { path: 'library', element: <LibraryPage /> },
            { path: 'requests', element: <RequestsPage /> },
            { path: 'watchlist', element: <WatchlistPage /> },
            { path: 'unbound/:year', element: <UnboundPage /> },
            { path: 'profile', element: <ProfilePage /> },
            {
              element: <RequirePermission permission={Permission.ManageLibrary} />,
              children: [
                { path: 'library/book/:id', element: <LibraryBookRedirect /> },
                {
                  path: 'activity',
                  element: <ActivityPage />,
                  children: [
                    { index: true, element: <Navigate to="queue" replace /> },
                    { path: 'queue', element: <QueuePage /> },
                    { path: 'queue/:id/import', element: <ImportReviewPage /> },
                    { path: 'history', element: <HistoryPage /> },
                    { path: 'wanted', element: <WantedPage /> },
                    { path: 'conversions', element: <ConversionsPage /> },
                    { path: 'blocklist', element: <BlocklistPage /> },
                    { path: 'import', element: <ImportPage /> },
                  ],
                },
              ],
            },
            {
              element: <RequirePermission permission={Permission.ManageUsers} />,
              children: [
                { path: 'users', element: <UsersPage /> },
                { path: 'users/:id', element: <UserPage /> },
              ],
            },
            {
              element: <RequirePermission permission={Permission.ManageSettings} />,
              children: [
                {
                  path: 'settings',
                  element: <SettingsPage />,
                  children: [
                    { index: true, element: <Navigate to="general" replace /> },
                    { path: 'general', element: <GeneralSettingsPage /> },
                    { path: 'plex', element: <PlexSettingsPage /> },
                    { path: 'media-management', element: <MediaManagementPage /> },
                    { path: 'profiles', element: <ProfilesPage /> },
                    { path: 'prowlarr', element: <ProwlarrSettingsPage /> },
                    { path: 'indexers', element: <IndexersPage /> },
                    { path: 'download-clients', element: <DownloadClientsPage /> },
                    { path: 'metadata', element: <MetadataSettingsPage /> },
                    { path: 'acquisition', element: <AcquisitionSettingsPage /> },
                    { path: 'notifications', element: <NotificationsSettingsPage /> },
                    { path: 'jobs', element: <JobsPage /> },
                    { path: 'about', element: <AboutSettingsPage /> },
                  ],
                },
              ],
            },
            { path: '*', element: <NotFoundPage /> },
          ],
        },
      ],
    },
  ],
  { basename: new URL(document.baseURI).pathname.replace(/\/$/, '') || '/' },
)
