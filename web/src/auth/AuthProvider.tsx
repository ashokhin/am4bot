import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { ApiError } from '../api/client'
import { authApi } from '../api/auth'
import type { User } from '../api/types'
import { AuthContext } from './AuthContext'

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | undefined>(undefined)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    authApi
      .me()
      .then(setUser)
      .catch((err: unknown) => {
        // 401 just means "not logged in yet" - not worth surfacing.
        if (!(err instanceof ApiError && err.status === 401)) {
          console.error('checking current session', err)
        }
      })
      .finally(() => setReady(true))
  }, [])

  const login = useCallback(async (login: string, password: string) => {
    const loggedInUser = await authApi.login({ login, password })
    setUser(loggedInUser)
  }, [])

  const loginWithPasskey = useCallback((loggedInUser: User) => {
    setUser(loggedInUser)
  }, [])

  const logout = useCallback(async () => {
    await authApi.logout()
    setUser(undefined)
  }, [])

  const refreshUser = useCallback(async () => {
    setUser(await authApi.me())
  }, [])

  const clearPasskeyPrompt = useCallback(() => {
    setUser((u) => (u ? { ...u, show_passkey_prompt: false } : u))
  }, [])

  return (
    <AuthContext.Provider value={{ user, ready, login, loginWithPasskey, logout, refreshUser, clearPasskeyPrompt }}>
      {children}
    </AuthContext.Provider>
  )
}
