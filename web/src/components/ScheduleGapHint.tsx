import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { nodesApi } from '../api/nodes'
import { formatDuration } from '../lib/duration'

interface Props {
  schedules: string[]
  timezone: string
  jitterSeconds: number
  timeoutSeconds: number
}

/** How long to wait for the next edit before asking the server. */
const CHECK_DELAY_MS = 400

/**
 * Shows how close together the schedule's triggers come, and warns when a run
 * may still be going on at the next one, which is then skipped. Only advice:
 * nothing is forbidden, and nothing is shown for a schedule that isn't valid.
 */
export function ScheduleGapHint({ schedules, timezone, jitterSeconds, timeoutSeconds }: Props) {
  const { t } = useTranslation()
  const [gap, setGap] = useState<number | null>(null)
  // a string, because the parent may pass an equal but new array
  const key = JSON.stringify(schedules)

  useEffect(() => {
    let stale = false

    const timer = setTimeout(() => {
      nodesApi
        .checkSchedule(JSON.parse(key) as string[], timezone)
        .then((res) => !stale && setGap(res.shortest_gap_seconds))
        .catch(() => !stale && setGap(null))
    }, CHECK_DELAY_MS)

    return () => {
      stale = true
      clearTimeout(timer)
    }
  }, [key, timezone])

  if (gap === null) {
    return null
  }

  const longest = jitterSeconds + timeoutSeconds
  const maxJitter = gap - timeoutSeconds

  return (
    <div role="status" className="text-xs">
      <p className="text-muted-foreground">{t('nodes.form.shortestGap', { gap: formatDuration(t, gap) })}</p>
      {longest > gap && (
        <p className="mt-1 text-amber-700 dark:text-amber-400" data-testid="schedule-overlap-warning">
          {t('nodes.form.overlapWarning', { longest: formatDuration(t, longest), gap: formatDuration(t, gap) })}{' '}
          {maxJitter >= 0 ? t('nodes.form.overlapMaxJitter', { max: maxJitter }) : t('nodes.form.overlapTimeout')}
        </p>
      )}
    </div>
  )
}
