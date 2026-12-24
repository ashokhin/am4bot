import type { TFunction } from 'i18next'

/** A duration in its two largest units, like "1 h 30 min" or "10 min". */
export function formatDuration(t: TFunction, totalSeconds: number): string {
  const total = Math.round(totalSeconds)
  const units = [
    [Math.floor(total / 86400), 'common.duration.days'],
    [Math.floor((total % 86400) / 3600), 'common.duration.hours'],
    [Math.floor((total % 3600) / 60), 'common.duration.minutes'],
    [total % 60, 'common.duration.seconds'],
  ] as const

  const first = units.findIndex(([value]) => value > 0)
  if (first < 0) {
    return t('common.duration.seconds', { value: 0 })
  }

  return units
    .slice(first, first + 2)
    .filter(([value]) => value > 0)
    .map(([value, key]) => t(key, { value }))
    .join(' ')
}
