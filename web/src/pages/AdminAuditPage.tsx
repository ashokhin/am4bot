import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { adminApi } from '../api/admin'
import type { AuditEvent } from '../api/types'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'

/** Actions whose target is a node id, shown as "node #id". */
const NODE_ACTIONS = new Set(['create_node', 'update_node', 'delete_node', 'run_node', 'set_node_log_level'])

/** Admin-only: every change made through the API, newest first, a page at a time. */
export function AdminAuditPage() {
  const { t } = useTranslation()
  const [events, setEvents] = useState<AuditEvent[]>([])
  const [nextBefore, setNextBefore] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)

  useEffect(() => {
    adminApi
      .listAuditEvents()
      .then((page) => {
        setEvents(page.events)
        setNextBefore(page.next_before)
      })
      .catch(() => setLoadError(true))
      .finally(() => setLoading(false))
  }, [])

  async function loadOlder() {
    setLoading(true)
    setLoadError(false)

    try {
      const page = await adminApi.listAuditEvents(nextBefore)
      setEvents((prev) => [...prev, ...page.events])
      setNextBefore(page.next_before)
    } catch {
      setLoadError(true)
    } finally {
      setLoading(false)
    }
  }

  function actionLabel(action: string) {
    return t(`audit.actions.${action}`, { defaultValue: action })
  }

  function target(e: AuditEvent) {
    if (e.target_login && !e.target_exists) {
      return e.target_login
    }

    if (e.target_login) {
      return (
        <Link to={`/admin/users/${e.target}`} className="text-primary hover:underline">
          {e.target_login}
        </Link>
      )
    }

    if (NODE_ACTIONS.has(e.action) && e.target) {
      return t('audit.node', { id: e.target })
    }

    return e.target || '—'
  }

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t('audit.title')}</h1>

      {loadError && (
        <p role="alert" className="text-destructive">
          {t('audit.errors.loadFailed')}
        </p>
      )}

      {!loading && !loadError && events.length === 0 && <p className="text-muted-foreground">{t('audit.empty')}</p>}

      {events.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('audit.table.time')}</TableHead>
              <TableHead>{t('audit.table.actor')}</TableHead>
              <TableHead>{t('audit.table.action')}</TableHead>
              <TableHead>{t('audit.table.target')}</TableHead>
              <TableHead className="hidden sm:table-cell">{t('audit.table.ip')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {events.map((e) => (
              <TableRow key={e.id}>
                <TableCell className="whitespace-nowrap text-muted-foreground">{new Date(e.created_at).toLocaleString()}</TableCell>
                <TableCell>
                  {e.actor_login}
                  {e.actor_role === 'admin' && (
                    <Badge variant="secondary" className="ml-2">
                      {t('audit.admin')}
                    </Badge>
                  )}
                </TableCell>
                <TableCell>{actionLabel(e.action)}</TableCell>
                <TableCell className="max-w-64 truncate">{target(e)}</TableCell>
                <TableCell className="hidden text-muted-foreground sm:table-cell">{e.ip}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {loading && <p className="text-muted-foreground">{t('common.loading')}</p>}

      {!loading && nextBefore > 0 && (
        <Button variant="outline" className="self-center" onClick={() => void loadOlder()}>
          {t('audit.loadMore')}
        </Button>
      )}
    </div>
  )
}
