import { useTranslation } from 'react-i18next'
import type { Node } from '../api/types'
import { Badge } from './ui/badge'

/** "5 minutes ago" in the given language. */
function timeAgo(language: string, date: Date): string {
  const minutes = Math.max(0, Math.round((Date.now() - date.getTime()) / 60_000))
  const format = new Intl.RelativeTimeFormat(language, { numeric: 'auto' })

  if (minutes < 60) {
    return format.format(-minutes, 'minute')
  }

  return minutes < 48 * 60 ? format.format(-Math.round(minutes / 60), 'hour') : format.format(-Math.round(minutes / (24 * 60)), 'day')
}

/** How a node's newest run went and how long ago it ended, for the lists of nodes. */
export function LastRun({ run }: { run: Node['last_run'] }) {
  const { t, i18n } = useTranslation()

  if (!run) {
    return <span className="text-muted-foreground">—</span>
  }

  const ended = new Date(run.ended_at)
  const failed = run.failed.map((service) => (service === 'sign_in' ? t('runs.signIn') : service)).join(', ')

  return (
    <div className="flex flex-col items-start gap-1" title={ended.toLocaleString()}>
      <Badge variant={run.ok ? 'success' : 'destructive'}>{run.ok ? t('runs.ok') : t('runs.partial')}</Badge>
      <span className="text-xs whitespace-normal text-muted-foreground">
        {timeAgo(i18n.language, ended)}
        {failed && ` · ${failed}`}
      </span>
    </div>
  )
}
