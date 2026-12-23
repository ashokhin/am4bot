import { createContext, useContext } from 'react'

export type Theme = 'light' | 'dark' | 'system'

export interface ThemeContextValue {
  theme: Theme
  setTheme: (theme: Theme) => void
}

/** ThemeContext carries ThemeProvider's state; read it through useTheme(). */
export const ThemeContext = createContext<ThemeContextValue | undefined>(undefined)

/** useTheme returns the current theme and its setter; it must be called inside a ThemeProvider. */
export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext)
  if (!ctx) {
    throw new Error('useTheme() must be called within a ThemeProvider')
  }

  return ctx
}
