import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { adminApi } from '../api/admin'
import { ApiError } from '../api/client'
import type { AdminNodeView, ServerVersion, UpdateStatus } from '../api/types'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { LastRun } from '../components/LastRun'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { usePolling } from '../hooks/usePolling'

/** How often to ask how a running update is going. */
const UPDATE_CHECK_MS = 3000

/**
 * Admin-only, read-only: every node across every user - see
 * requireNonAdminUser's doc comment on why an admin has none of their own
 * to create or edit here, only visibility into everyone else's.
 */
export function AdminNodesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [nodes, setNodes] = useState<AdminNodeView[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)
  const [confirmUpdateOpen, setConfirmUpdateOpen] = useState(false)
  const [starting, setStarting] = useState(false)
  const [update, setUpdate] = useState<UpdateStatus | undefined>(undefined)
  const [server, setServer] = useState<ServerVersion | undefined>(undefined)
  const serverVersion = server?.version ?? ''
  const updating = update?.state === 'running'

  const loadUpdate = useCallback(
    () =>
      adminApi
        .getUpdateStatus()
        .then(setUpdate)
        .catch(() => {
          /* best-effort - the page works without the progress line */
        }),
    [],
  )

  useEffect(() => void loadUpdate(), [loadUpdate])

  useEffect(() => {
    adminApi
      .getVersion()
      .then(setServer)
      .catch(() => {
        /* best-effort - purely informational */
      })
  }, [])

  useEffect(() => {
    if (!updating) {
      return
    }

    const timer = setInterval(() => void loadUpdate(), UPDATE_CHECK_MS)

    return () => clearInterval(timer)
  }, [updating, loadUpdate])

  async function handleUpdateAll() {
    setStarting(true)

    try {
      const { total } = await adminApi.updateAllNodes()

      if (total === 0) {
        toast.info(t('adminNodes.updateAll.nothing'))
      }
    } catch (err) {
      toast.error(t(err instanceof ApiError && err.status === 409 ? 'adminNodes.updateAll.alreadyRunning' : 'adminNodes.updateAll.failed'))
    } finally {
      setStarting(false)
      void loadUpdate()
    }
  }

  // A failed refresh keeps the list that is already there.
  const listMissing = loadError && nodes.length === 0

  usePolling(() => {
    adminApi
      .listAllNodes()
      .then((list) => {
        setNodes(list)
        setLoadError(false)
      })
      .catch(() => setLoadError(true))
      .finally(() => setLoading(false))
  }, [])

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold">{t('adminNodes.title')}</h1>
          {serverVersion && (
            <p className="text-sm text-muted-foreground">{t('adminNodes.serverVersion', { version: serverVersion })}</p>
          )}
        </div>
        <Button variant="outline" disabled={starting || updating} onClick={() => setConfirmUpdateOpen(true)} data-testid="update-all-nodes">
          {t('adminNodes.updateAll.button')}
        </Button>
      </div>

      {server && <OrchestratorStatus orchestrator={server.orchestrator} />}
      {update && <UpdateProgress update={update} />}

      {loading && <p className="text-muted-foreground">{t('common.loading')}</p>}
      {listMissing && (
        <p role="alert" className="text-destructive">
          {t('adminNodes.errors.loadFailed')}
        </p>
      )}

      {!loading && !listMissing && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('adminNodes.table.id')}</TableHead>
              <TableHead>{t('adminNodes.table.owner')}</TableHead>
              <TableHead>{t('adminNodes.table.name')}</TableHead>
              {/* Hidden below sm -- the row navigates to the node's own
                  detail page, which shows the full service list. */}
              <TableHead className="hidden sm:table-cell">{t('adminNodes.table.services')}</TableHead>
              <TableHead className="hidden sm:table-cell">{t('adminNodes.table.version')}</TableHead>
              <TableHead>{t('adminNodes.table.lastRun')}</TableHead>
              <TableHead>{t('adminNodes.table.status')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {nodes.map((node) => (
              <TableRow key={node.id} className="cursor-pointer" onClick={() => navigate(`/admin/nodes/${node.id}`)}>
                <TableCell className="font-mono text-muted-foreground">{node.id}</TableCell>
                <TableCell className="font-medium">{node.owner_login}</TableCell>
                <TableCell>
                  {node.name}
                  {node.is_default && (
                    <Badge variant="secondary" className="ml-2">
                      {t('nodes.defaultBadge')}
                    </Badge>
                  )}
                </TableCell>
                <TableCell className="hidden max-w-72 truncate text-muted-foreground sm:table-cell">
                  {node.services.join(', ') || '—'}
                </TableCell>
                <TableCell className="hidden whitespace-nowrap sm:table-cell">
                  <AmbotVersion version={node.ambot_version} serverVersion={serverVersion} />
                </TableCell>
                <TableCell>
                  <LastRun run={node.last_run} />
                </TableCell>
                <TableCell>
                  <Badge variant={node.enabled ? 'success' : 'secondary'}>
                    {node.enabled ? t('nodes.status.enabled') : t('nodes.status.disabled')}
                  </Badge>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <ConfirmDialog
        open={confirmUpdateOpen}
        onOpenChange={setConfirmUpdateOpen}
        title={t('adminNodes.updateAll.button')}
        description={t('adminNodes.updateAll.confirm')}
        onConfirm={() => void handleUpdateAll()}
      />
    </div>
  )
}

/** One line on the process that carries out every change to a node. */
function OrchestratorStatus({ orchestrator }: { orchestrator: ServerVersion['orchestrator'] }) {
  const { t } = useTranslation()

  if (orchestrator?.online) {
    return (
      <p className="text-sm text-muted-foreground">
        {t('adminNodes.orchestrator.online', { version: orchestrator.version || t('adminNodes.versionUnknown') })}
      </p>
    )
  }

  return (
    <p role="alert" className="text-sm text-destructive">
      {orchestrator
        ? t('adminNodes.orchestrator.offline', { date: new Date(orchestrator.seen_at).toLocaleString() })
        : t('adminNodes.orchestrator.never')}
    </p>
  )
}

/** One line on the running update, or on how the last one ended. */
function UpdateProgress({ update }: { update: UpdateStatus }) {
  const { t } = useTranslation()
  const values = {
    name: update.node_name ?? '?',
    id: update.node_id ?? '?',
    position: update.position,
    total: update.total,
    error: update.error ?? '',
    date: update.updated_at ? new Date(update.updated_at).toLocaleString() : '',
  }

  switch (update.state) {
    case 'running':
      return (
        <p role="status" className="text-sm">
          {t('adminNodes.updateAll.running', values)}
        </p>
      )
    case 'failed':
      return (
        <p role="alert" className="text-sm text-destructive [overflow-wrap:anywhere]">
          {t('adminNodes.updateAll.stopped', values)}
        </p>
      )
    case 'done':
      return <p className="text-sm text-muted-foreground">{t('adminNodes.updateAll.done', values)}</p>
    default:
      return null
  }
}

/** The bot's version, marked when it isn't the server's: both are released together. */
function AmbotVersion({ version, serverVersion }: { version: string | null; serverVersion: string }) {
  const { t } = useTranslation()

  if (!version) {
    return <span className="text-muted-foreground">{t('adminNodes.versionUnknown')}</span>
  }

  return (
    <>
      {version}
      {serverVersion && version !== serverVersion && (
        <Badge variant="outline" className="ml-2">
          {t('adminNodes.versionDiffers')}
        </Badge>
      )}
    </>
  )
}
