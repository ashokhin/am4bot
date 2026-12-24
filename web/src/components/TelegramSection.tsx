import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError } from '../api/client'
import { telegramApi } from '../api/telegram'
import type { TelegramStatus } from '../api/types'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'

/** How often to check whether the user has pressed Start in Telegram. */
const LINK_CHECK_MS = 3000

/**
 * Opt-in Telegram notifications about the user's nodes. Renders nothing when
 * this deployment has no bot.
 */
export function TelegramSection() {
  const { t, i18n } = useTranslation()
  const [status, setStatus] = useState<TelegramStatus | undefined>(undefined)
  const [linkUrl, setLinkUrl] = useState<string | undefined>(undefined)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    telegramApi
      .status()
      .then(setStatus)
      .catch(() => {
        /* best-effort - an optional section is simply not shown */
      })
  }, [])

  useEffect(() => {
    if (!linkUrl) {
      return
    }

    const timer = setInterval(() => {
      telegramApi
        .status()
        .then((s) => {
          setStatus(s)
          if (s.linked) {
            setLinkUrl(undefined)
          }
        })
        .catch(() => {
          /* the next check may succeed */
        })
    }, LINK_CHECK_MS)

    return () => clearInterval(timer)
  }, [linkUrl])

  async function handleConnect() {
    setBusy(true)

    try {
      setLinkUrl((await telegramApi.link(i18n.resolvedLanguage ?? 'en')).url)
    } catch (err) {
      toast.error(t(err instanceof ApiError && err.status === 503 ? 'telegram.errors.unreachable' : 'telegram.errors.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function handleDisconnect() {
    setBusy(true)

    try {
      await telegramApi.unlink()
      setStatus({ available: true, linked: false })
    } catch {
      toast.error(t('telegram.errors.failed'))
    } finally {
      setBusy(false)
    }
  }

  if (!status?.available) {
    return null
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('telegram.title')}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <p className="text-sm text-muted-foreground">{t('telegram.description')}</p>
        {status.linked ? (
          <div className="flex items-center gap-3">
            <p className="text-sm">{t('telegram.connected')}</p>
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void handleDisconnect()}>
              {t('telegram.disconnect')}
            </Button>
          </div>
        ) : linkUrl ? (
          <>
            <Button asChild className="w-fit">
              <a href={linkUrl} target="_blank" rel="noreferrer">
                {t('telegram.open')}
              </a>
            </Button>
            <p className="text-sm text-muted-foreground">{t('telegram.pressStart')}</p>
          </>
        ) : (
          <Button type="button" variant="outline" className="w-fit" disabled={busy} onClick={() => void handleConnect()}>
            {t('telegram.connect')}
          </Button>
        )}
      </CardContent>
    </Card>
  )
}
