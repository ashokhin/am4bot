import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError } from '../api/client'
import type { NodeRun, RunsPage } from '../api/types'
import { FailureScreenshot } from './FailureScreenshot'
import { Badge } from './ui/badge'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'

interface RunHistoryProps {
  nodeId: number
  /** The owner's or the admin's endpoint; must be a stable reference. */
  loadPage: (nodeId: number, before?: number) => Promise<RunsPage>
  /** The address of a failure's screenshot, for the same reader. */
  screenshotUrl: (nodeId: number, runId: number, service: string) => string
  /** Starts a run outside the schedule; left out where that isn't allowed. */
  runNow?: (nodeId: number) => Promise<void>
}

/** How often to look for the result of a requested run, and for how long. */
const RUN_CHECK_MS = 10_000
const RUN_WAIT_MS = 15 * 60_000

/** A node's finished runs, newest first, with the reason of every failure. */
export function RunHistory({ nodeId, loadPage, screenshotUrl, runNow }: RunHistoryProps) {
  const { t } = useTranslation()
  const [runs, setRuns] = useState<NodeRun[]>([])
  const [nextBefore, setNextBefore] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)
  // When a run was requested here; unset once its result has arrived.
  const [requestedAt, setRequestedAt] = useState<number | undefined>(undefined)

  // before 0 replaces the list with the newest page, anything else extends it.
  const load = useCallback(
    (before: number) =>
      loadPage(nodeId, before)
        .then((page) => {
          setRuns((prev) => (before ? [...prev, ...page.runs] : page.runs))
          setNextBefore(page.next_before)
          setLoadError(false)
        })
        .catch(() => setLoadError(true))
        .finally(() => setLoading(false)),
    [nodeId, loadPage],
  )

  useEffect(() => void load(0), [load])

  useEffect(() => {
    if (requestedAt === undefined) {
      return
    }

    const timer = setInterval(() => {
      if (Date.now() - requestedAt > RUN_WAIT_MS) {
        setRequestedAt(undefined)

        return
      }

      loadPage(nodeId, 0)
        .then((page) => {
          // ended after the request: the requested run, or the one it joined
          const newest = page.runs.find((run) => !run.skipped)
          if (newest && Date.parse(newest.started_at) + newest.duration_seconds * 1000 > requestedAt) {
            setRuns(page.runs)
            setNextBefore(page.next_before)
            setRequestedAt(undefined)
          }
        })
        .catch(() => {
          /* the next check may succeed */
        })
    }, RUN_CHECK_MS)

    return () => clearInterval(timer)
  }, [requestedAt, nodeId, loadPage])

  async function handleRunNow() {
    if (!runNow) {
      return
    }

    setRequestedAt(Date.now())

    try {
      await runNow(nodeId)
    } catch (err) {
      setRequestedAt(undefined)
      toast.error(t(err instanceof ApiError && err.status === 409 ? 'runs.errors.disabled' : 'runs.errors.runFailed'))
    }
  }

  function reload(before: number) {
    setLoading(true)
    void load(before)
  }

  function duration(totalSeconds: number) {
    const total = Math.round(totalSeconds)
    const minutes = Math.floor(total / 60)
    const seconds = total % 60
    return minutes > 0 ? t('runs.minutes', { minutes, seconds }) : t('runs.seconds', { seconds })
  }

  function serviceName(service: string) {
    return service === 'sign_in' ? t('runs.signIn') : service
  }

  // They come in the order they were reported in: a run after those that were
  // skipped because of it.
  const newestFirst = [...runs].sort((a, b) => Date.parse(b.started_at) - Date.parse(a.started_at))

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between">
        <CardTitle className="text-base">{t('runs.title')}</CardTitle>
        <div className="flex gap-2">
          {runNow && (
            <Button type="button" size="sm" disabled={requestedAt !== undefined} onClick={() => void handleRunNow()}>
              {t('runs.runNow')}
            </Button>
          )}
          <Button type="button" variant="outline" size="sm" disabled={loading} onClick={() => reload(0)}>
            {t('runs.refresh')}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {requestedAt !== undefined && (
          <p role="status" className="text-sm text-muted-foreground">
            {t('runs.waiting')}
          </p>
        )}
        {loadError && (
          <p role="alert" className="text-sm text-destructive">
            {t('runs.errors.loadFailed')}
          </p>
        )}
        {!loading && !loadError && runs.length === 0 && <p className="text-sm text-muted-foreground">{t('runs.empty')}</p>}

        {runs.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('runs.table.time')}</TableHead>
                <TableHead className="hidden sm:table-cell">{t('runs.table.duration')}</TableHead>
                <TableHead>{t('runs.table.result')}</TableHead>
                <TableHead>{t('runs.table.details')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {newestFirst.map((run) => {
                const ok = run.failures.length === 0 && run.not_run.length === 0
                return (
                  <TableRow key={run.id}>
                    <TableCell className="whitespace-normal align-top text-muted-foreground sm:whitespace-nowrap">
                      {new Date(run.started_at).toLocaleString()}
                    </TableCell>
                    <TableCell className="hidden whitespace-nowrap align-top sm:table-cell">{run.skipped ? '—' : duration(run.duration_seconds)}</TableCell>
                    <TableCell className="align-top">
                      {run.skipped ? (
                        <Badge variant="secondary">{t('runs.skipped')}</Badge>
                      ) : (
                        <Badge variant={ok ? 'success' : 'destructive'}>{ok ? t('runs.ok') : t('runs.partial')}</Badge>
                      )}
                    </TableCell>
                    <TableCell className="min-w-32 whitespace-normal align-top text-sm [overflow-wrap:anywhere]">
                      {run.skipped && <p className="text-muted-foreground">{t('runs.skippedReason')}</p>}
                      {run.failures.map((f) => (
                        <p key={f.service}>
                          <span className="font-medium">{serviceName(f.service)}</span>
                          {f.error && <span className="text-muted-foreground">: {f.error}</span>}
                          {run.screenshots?.includes(f.service) && (
                            <>
                              {' '}
                              <FailureScreenshot
                                url={screenshotUrl(nodeId, run.id, f.service)}
                                service={serviceName(f.service)}
                                time={new Date(run.started_at).toLocaleString()}
                              />
                            </>
                          )}
                        </p>
                      ))}
                      {run.not_run.length > 0 && (
                        <p className="text-muted-foreground">{t('runs.notRun', { services: run.not_run.join(', ') })}</p>
                      )}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        )}

        {loading && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}

        {!loading && nextBefore > 0 && (
          <Button type="button" variant="outline" className="self-center" onClick={() => reload(nextBefore)}>
            {t('runs.loadMore')}
          </Button>
        )}
      </CardContent>
    </Card>
  )
}
