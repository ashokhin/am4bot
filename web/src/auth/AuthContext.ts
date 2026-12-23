import { createContext, useContext } from 'react'
import type { User } from '../api/types'

/** AuthState is what useAuth() returns: the signed-in user plus the actions that change who is signed in. */
export interface AuthState {
  /** undefined while the initial /api/me check is in flight. */
  user: User | undefined
  /** true once the initial /api/me check has resolved (either way). */
  ready: boolean
  login: (login: string, password: string) => Promise<void>
  /** Sets the signed-in user straight from a finished passkey login ceremony - LoginPage's "sign in with passkey" button already has the User the server returned, no need to re-fetch /api/me. */
  loginWithPasskey: (loggedInUser: User) => void
  logout: () => Promise<void>
  /** Re-fetches /api/me - call after a self-service change (e.g. picking a VPN region) so the rest of the app sees the new state without a full reload. */
  refreshUser: () => Promise<void>
  /** Clears show_passkey_prompt locally once the post-login prompt has been handled (added a passkey, or skipped) - avoids an extra /api/me round trip just to make the modal stay closed. */
  clearPasskeyPrompt: () => void
}

/** AuthContext carries AuthProvider's state; read it through useAuth(). */
export const AuthContext = createContext<AuthState | undefined>(undefined)

/** useAuth returns the current AuthState; it must be called inside an AuthProvider. */
export function useAuth(): AuthState {
  const ctx = useContext(AuthContext)
  if (!ctx) {
    throw new Error('useAuth() must be called within an AuthProvider')
  }

  return ctx
}
