import { useEffect, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { authApi } from '../api/auth'
import { ApiError } from '../api/client'
import { addPasskey, passkeysApi } from '../api/passkeys'
import { passwordChangeErrorKey } from '../lib/passwordErrors'
import { useAuth } from '../auth/AuthContext'
import { vpnRegionsApi } from '../api/vpnRegions'
import type { LoginActivityEntry, Passkey, Session, VPNRegion } from '../api/types'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { LoginActivityTable } from '../components/LoginActivityTable'
import { TelegramSection } from '../components/TelegramSection'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Input } from '../components/ui/input'
import { Label } from '../components/ui/label'
import { PasswordInput } from '../components/ui/password-input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '../components/ui/select'
import { browserName } from '../lib/browser'

const NONE = '__none__'

/**
 * Every signed-in user's own account settings - admin included (display
 * name + password change apply to everyone). VPN region is the one
 * section that's non-admin-only: an admin has no nodes of their own to
 * apply it to (see internal/store/vpn_regions.go's doc comment for the
 * per-user, applies-to-every-node model).
 */
export function SettingsPage() {
  const { t } = useTranslation()
  const { user } = useAuth()

  return (
    <div className="flex max-w-6xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t('settings.title')}</h1>

      <AccountSection />

      <PasskeysSection />

      {!user?.is_admin && <VPNRegionSection />}

      {!user?.is_admin && <TelegramSection />}

      <SessionsSection />

      <LoginActivitySection />
    </div>
  )
}

/** The browsers the user is signed in on; any but this one can be signed out. */
function SessionsSection() {
  const { t } = useTranslation()
  const [sessions, setSessions] = useState<Session[]>([])
  const [loading, setLoading] = useState(true)
  const [endingID, setEndingID] = useState<string | undefined>(undefined)

  useEffect(() => {
    authApi
      .mySessions()
      .then(setSessions)
      .catch(() => {
        /* best-effort - an empty list is an acceptable degrade */
      })
      .finally(() => setLoading(false))
  }, [])

  async function handleEnd(id: string) {
    setEndingID(id)

    try {
      await authApi.endMySession(id)
      setSessions((prev) => prev.filter((s) => s.id !== id))
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        // it has ended by itself in the meantime
        setSessions((prev) => prev.filter((s) => s.id !== id))
      } else {
        toast.error(t('sessions.endError'))
      }
    } finally {
      setEndingID(undefined)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('sessions.title')}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <p className="text-sm text-muted-foreground">{t('sessions.description')}</p>
        {loading ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {sessions.map((s) => (
              <li key={s.id} className="flex items-center justify-between gap-3 rounded-md border p-3">
                <div className="min-w-0">
                  <p className="text-sm break-words" title={s.user_agent}>
                    {browserName(s.user_agent) ?? (s.user_agent || t('sessions.unknownBrowser'))}
                  </p>
                  <p className="text-xs text-muted-foreground">
                    {t('sessions.started', { date: new Date(s.created_at).toLocaleString() })}
                    {s.ip && ` · ${s.ip}`}
                  </p>
                </div>
                {s.current ? (
                  <Badge variant="secondary" className="shrink-0">
                    {t('sessions.current')}
                  </Badge>
                ) : (
                  <Button type="button" variant="outline" size="sm" disabled={endingID === s.id} onClick={() => void handleEnd(s.id)}>
                    {t('sessions.end')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}

function LoginActivitySection() {
  const { t } = useTranslation()
  const [entries, setEntries] = useState<LoginActivityEntry[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    authApi
      .myLoginActivity()
      .then(setEntries)
      .catch(() => {
        /* best-effort - an empty activity table is an acceptable degrade */
      })
      .finally(() => setLoading(false))
  }, [])

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('loginActivity.title')}</CardTitle>
      </CardHeader>
      <CardContent>
        {loading ? <p className="text-sm text-muted-foreground">{t('common.loading')}</p> : <LoginActivityTable entries={entries} />}
      </CardContent>
    </Card>
  )
}

function AccountSection() {
  const { t } = useTranslation()
  const { user, refreshUser } = useAuth()

  const [displayName, setDisplayName] = useState(user?.display_name ?? '')
  const [savingName, setSavingName] = useState(false)

  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [passwordError, setPasswordError] = useState<string | undefined>(undefined)
  const [savingPassword, setSavingPassword] = useState(false)

  async function handleSaveName(e: FormEvent) {
    e.preventDefault()
    setSavingName(true)

    try {
      await authApi.setMyDisplayName({ display_name: displayName || null })
      await refreshUser()
      toast.success(t('settings.saved'))
    } catch {
      toast.error(t('settings.errors.saveFailed'))
    } finally {
      setSavingName(false)
    }
  }

  async function handleChangePassword(e: FormEvent) {
    e.preventDefault()
    setPasswordError(undefined)

    if (newPassword !== confirmPassword) {
      setPasswordError(t('settings.errors.passwordMismatch'))

      return
    }

    setSavingPassword(true)

    try {
      await authApi.setMyPassword({ current_password: currentPassword, new_password: newPassword })
      setCurrentPassword('')
      setNewPassword('')
      setConfirmPassword('')
      toast.success(t('settings.passwordChanged'))
    } catch (err) {
      setPasswordError(t(passwordChangeErrorKey(err)))
    } finally {
      setSavingPassword(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('settings.account')}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        <div className="flex flex-col gap-1.5">
          <Label>{t('common.login')}</Label>
          <p className="text-sm">{user?.login}</p>
        </div>

        <div className="flex flex-col gap-1.5">
          <Label>{t('users.table.uuid')}</Label>
          <p className="font-mono text-xs text-muted-foreground">{user?.uuid}</p>
        </div>

        <form onSubmit={(e) => void handleSaveName(e)} className="flex flex-col gap-2">
          <Label htmlFor="display-name">{t('settings.displayName')}</Label>
          <div className="flex gap-2">
            <Input
              id="display-name"
              type="text"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              placeholder={user?.login}
            />
            <Button type="submit" variant="outline" disabled={savingName}>
              {t('common.save')}
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">{t('settings.displayNameHint')}</p>
        </form>

        <form onSubmit={(e) => void handleChangePassword(e)} className="flex flex-col gap-2">
          <Label>{t('settings.changePassword')}</Label>
          <PasswordInput
            value={currentPassword}
            onChange={(e) => setCurrentPassword(e.target.value)}
            placeholder={t('settings.currentPassword')}
            autoComplete="current-password"
            required
          />
          <PasswordInput
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            placeholder={t('settings.newPassword')}
            autoComplete="new-password"
            minLength={10}
            required
          />
          <PasswordInput
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
            placeholder={t('settings.confirmPassword')}
            required
          />
          <p className="text-xs text-muted-foreground">{t('settings.passwordRules')}</p>
          {passwordError && (
            <p role="alert" className="text-sm text-destructive">
              {passwordError}
            </p>
          )}
          <Button type="submit" variant="outline" disabled={savingPassword} className="w-fit">
            {t('settings.changePassword')}
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}

function formatPasskeyDate(iso: string): string {
  return new Date(iso).toLocaleDateString()
}

function PasskeysSection() {
  const { t } = useTranslation()
  const [passkeys, setPasskeys] = useState<Passkey[]>([])
  const [loading, setLoading] = useState(true)
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [adding, setAdding] = useState(false)
  const [deletingID, setDeletingID] = useState<number | undefined>(undefined)
  const [confirmDeleteID, setConfirmDeleteID] = useState<number | undefined>(undefined)

  function load() {
    return passkeysApi
      .list()
      .then(setPasskeys)
      .catch(() => {
        /* best-effort - an empty list is an acceptable degrade */
      })
  }

  useEffect(() => {
    load().finally(() => setLoading(false))
  }, [])

  async function handleAdd(e: FormEvent) {
    e.preventDefault()
    setAdding(true)

    try {
      await addPasskey(name || navigator.userAgent, password)
      setName('')
      setPassword('')
      await load()
      toast.success(t('settings.saved'))
    } catch (err) {
      toast.error(t(err instanceof ApiError && err.status === 403 ? 'passkeys.wrongPassword' : 'passkeys.addError'))
    } finally {
      setAdding(false)
    }
  }

  async function handleDelete(id: number) {
    setDeletingID(id)

    try {
      await passkeysApi.delete(id)
      await load()
    } catch {
      toast.error(t('passkeys.deleteError'))
    } finally {
      setDeletingID(undefined)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('passkeys.settingsTitle')}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <p className="text-sm text-muted-foreground">{t('passkeys.settingsDescription')}</p>

        {loading ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : passkeys.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('passkeys.noPasskeys')}</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {passkeys.map((p) => (
              <li key={p.id} className="flex items-center justify-between gap-2 rounded-md border p-3">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">{p.name}</p>
                  <p className="text-xs text-muted-foreground">
                    {t('passkeys.created', { date: formatPasskeyDate(p.created_at) })}
                    {' · '}
                    {p.last_used_at ? t('passkeys.lastUsed', { date: formatPasskeyDate(p.last_used_at) }) : t('passkeys.neverUsed')}
                  </p>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={deletingID === p.id}
                  onClick={() => setConfirmDeleteID(p.id)}
                >
                  {t('passkeys.delete')}
                </Button>
              </li>
            ))}
          </ul>
        )}

        <form onSubmit={(e) => void handleAdd(e)} className="flex flex-col gap-2 sm:flex-row">
          <Input
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('passkeys.namePrompt')}
            className="sm:flex-1"
          />
          <PasswordInput
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={t('passkeys.passwordPlaceholder')}
            autoComplete="current-password"
            required
            className="sm:flex-1"
          />
          <Button type="submit" variant="outline" disabled={adding} className="w-fit">
            {t('passkeys.addPasskey')}
          </Button>
        </form>
      </CardContent>

      <ConfirmDialog
        open={confirmDeleteID !== undefined}
        onOpenChange={(open) => !open && setConfirmDeleteID(undefined)}
        title={t('passkeys.delete')}
        description={t('passkeys.deleteConfirm')}
        destructive
        onConfirm={() => confirmDeleteID !== undefined && void handleDelete(confirmDeleteID)}
      />
    </Card>
  )
}

function VPNRegionSection() {
  const { t } = useTranslation()
  const { user, refreshUser } = useAuth()
  const [regions, setRegions] = useState<VPNRegion[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    vpnRegionsApi
      .list()
      .then(setRegions)
      .catch(() => setLoadError(true))
      .finally(() => setLoading(false))
  }, [])

  async function handleChange(value: string) {
    setSaving(true)

    try {
      await vpnRegionsApi.setMyRegion({ vpn_region_id: value === NONE ? null : Number(value) })
      await refreshUser()
      toast.success(t('settings.saved'))
    } catch (err) {
      // 409: the admin hasn't configured the shared VPN provider account
      // yet (see handleSetMyVPNRegion) - nothing the user can fix.
      toast.error(err instanceof ApiError && err.status === 409 ? t('settings.errors.vpnNotConfigured') : t('settings.errors.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t('settings.vpnRegion')}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        <Label htmlFor="vpn-region">{t('settings.vpnRegion')}</Label>
        <Select
          value={user?.vpn_region_id ? String(user.vpn_region_id) : NONE}
          disabled={loading || saving}
          onValueChange={(v) => void handleChange(v)}
        >
          <SelectTrigger id="vpn-region" data-testid="vpn-region" className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NONE}>{t('settings.vpnRegionNone')}</SelectItem>
            {regions.map((r) => (
              <SelectItem key={r.id} value={String(r.id)}>
                {r.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <p className="text-sm text-muted-foreground">{t('settings.vpnRegionHint')}</p>
        {loadError && (
          <p role="alert" className="text-sm text-destructive">
            {t('settings.errors.loadFailed')}
          </p>
        )}
      </CardContent>
    </Card>
  )
}
