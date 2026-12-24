import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from './ui/dialog'

interface FailureScreenshotProps {
  /** Address of the picture. */
  url: string
  /** The failed service, as shown to people. */
  service: string
  /** When the run started, as shown to people. */
  time: string
}

/** A link that opens what the game showed when a service failed. */
export function FailureScreenshot({ url, service, time }: FailureScreenshotProps) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState(false)

  return (
    <Dialog onOpenChange={() => setFailed(false)}>
      <DialogTrigger asChild>
        <Button type="button" variant="link" size="sm" className="h-auto p-0">
          {t('runs.screenshot.open')}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[95vh] max-w-[95vw] overflow-y-auto lg:max-w-5xl">
        <DialogHeader>
          <DialogTitle>{t('runs.screenshot.title', { service })}</DialogTitle>
          <DialogDescription>{time}</DialogDescription>
        </DialogHeader>
        {failed ? (
          <p role="alert" className="text-sm text-destructive">
            {t('runs.screenshot.loadFailed')}
          </p>
        ) : (
          <a href={url} target="_blank" rel="noreferrer" title={t('runs.screenshot.fullSize')}>
            <img
              src={url}
              alt={t('runs.screenshot.title', { service })}
              className="w-full rounded border"
              onError={() => setFailed(true)}
            />
          </a>
        )}
      </DialogContent>
    </Dialog>
  )
}
