import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { NodeRun, RunsPage } from '../api/types'
import { Badge } from './ui/badge'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'

interface RunHistoryProps {
  nodeId: number
  /** The owner's or the admin's endpoint; must be a stable reference. */
  loadPage: (nodeId: number, before?: number) => Promise<RunsPage>
}

/** A node's finished runs, newest first, with the reason of every failure. */
export function RunHistory({ nodeId, loadPage }: RunHistoryProps) {
  const { t } = useTranslation()
  const [runs, setRuns] = useState<NodeRun[]>([])
  const [nextBefore, setNextBefore] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)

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

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between">
        <CardTitle className="text-base">{t('runs.title')}</CardTitle>
        <Button type="button" variant="outline" size="sm" disabled={loading} onClick={() => reload(0)}>
          {t('runs.refresh')}
        </Button>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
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
              {runs.map((run) => {
                const ok = run.failures.length === 0 && run.not_run.length === 0
                return (
                  <TableRow key={run.id}>
                    <TableCell className="whitespace-normal align-top text-muted-foreground sm:whitespace-nowrap">
                      {new Date(run.started_at).toLocaleString()}
                    </TableCell>
                    <TableCell className="hidden whitespace-nowrap align-top sm:table-cell">{duration(run.duration_seconds)}</TableCell>
                    <TableCell className="align-top">
                      <Badge variant={ok ? 'success' : 'destructive'}>{ok ? t('runs.ok') : t('runs.partial')}</Badge>
                    </TableCell>
                    <TableCell className="min-w-32 whitespace-normal align-top text-sm [overflow-wrap:anywhere]">
                      {run.failures.map((f) => (
                        <p key={f.service}>
                          <span className="font-medium">{f.service === 'sign_in' ? t('runs.signIn') : f.service}</span>
                          {f.error && <span className="text-muted-foreground">: {f.error}</span>}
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
