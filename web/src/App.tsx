import { lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, Route, Routes } from 'react-router-dom'
import { AuthProvider } from './auth/AuthProvider'
import { AdminRoute } from './components/AdminRoute'
import { Layout } from './components/Layout'
import { NonAdminRoute } from './components/NonAdminRoute'
import { ProtectedRoute } from './components/ProtectedRoute'
import { LoginPage } from './pages/LoginPage'

// Every page except the login screen loads on first visit, so signing in
// doesn't download the charting library and admin screens up front.
const AdminAuditPage = lazy(() => import('./pages/AdminAuditPage').then((m) => ({ default: m.AdminAuditPage })))
const AdminMetricsPage = lazy(() => import('./pages/AdminMetricsPage').then((m) => ({ default: m.AdminMetricsPage })))
const AdminNodeDetailPage = lazy(() => import('./pages/AdminNodeDetailPage').then((m) => ({ default: m.AdminNodeDetailPage })))
const AdminNodesPage = lazy(() => import('./pages/AdminNodesPage').then((m) => ({ default: m.AdminNodesPage })))
const AdminPrometheusPage = lazy(() => import('./pages/AdminPrometheusPage').then((m) => ({ default: m.AdminPrometheusPage })))
const AdminUserDetailPage = lazy(() => import('./pages/AdminUserDetailPage').then((m) => ({ default: m.AdminUserDetailPage })))
const AdminUsersPage = lazy(() => import('./pages/AdminUsersPage').then((m) => ({ default: m.AdminUsersPage })))
const AdminVPNPage = lazy(() => import('./pages/AdminVPNPage').then((m) => ({ default: m.AdminVPNPage })))
const ChangePasswordPage = lazy(() => import('./pages/ChangePasswordPage').then((m) => ({ default: m.ChangePasswordPage })))
const MetricsPage = lazy(() => import('./pages/MetricsPage').then((m) => ({ default: m.MetricsPage })))
const NodeFormPage = lazy(() => import('./pages/NodeFormPage').then((m) => ({ default: m.NodeFormPage })))
const NodesPage = lazy(() => import('./pages/NodesPage').then((m) => ({ default: m.NodesPage })))
const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })))

function PageFallback() {
  const { t } = useTranslation()
  return <p className="text-muted-foreground">{t('common.loading')}</p>
}

export function App() {
  return (
    <AuthProvider>
      <Layout>
        <Suspense fallback={<PageFallback />}>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route
              path="/change-password"
              element={
                <ProtectedRoute>
                  <ChangePasswordPage />
                </ProtectedRoute>
              }
            />
            <Route
              path="/nodes"
              element={
                <NonAdminRoute>
                  <NodesPage />
                </NonAdminRoute>
              }
            />
            <Route
              path="/nodes/new"
              element={
                <NonAdminRoute>
                  <NodeFormPage />
                </NonAdminRoute>
              }
            />
            <Route
              path="/nodes/:id"
              element={
                <NonAdminRoute>
                  <NodeFormPage />
                </NonAdminRoute>
              }
            />
            <Route
              path="/settings"
              element={
                <ProtectedRoute>
                  <SettingsPage />
                </ProtectedRoute>
              }
            />
            <Route
              path="/metrics"
              element={
                <NonAdminRoute>
                  <MetricsPage />
                </NonAdminRoute>
              }
            />
            <Route
              path="/users"
              element={
                <AdminRoute>
                  <AdminUsersPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/users/:uuid"
              element={
                <AdminRoute>
                  <AdminUserDetailPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/audit"
              element={
                <AdminRoute>
                  <AdminAuditPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/nodes"
              element={
                <AdminRoute>
                  <AdminNodesPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/nodes/:id"
              element={
                <AdminRoute>
                  <AdminNodeDetailPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/vpn"
              element={
                <AdminRoute>
                  <AdminVPNPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/prometheus"
              element={
                <AdminRoute>
                  <AdminPrometheusPage />
                </AdminRoute>
              }
            />
            <Route
              path="/admin/metrics"
              element={
                <AdminRoute>
                  <AdminMetricsPage />
                </AdminRoute>
              }
            />
            <Route path="*" element={<Navigate to="/nodes" replace />} />
          </Routes>
        </Suspense>
      </Layout>
    </AuthProvider>
  )
}
