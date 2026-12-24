import { api } from './client'
import type { TelegramStatus } from './types'

export const telegramApi = {
  status: () => api.get<TelegramStatus>('/api/me/telegram'),
  // The language is the one the bot will write in.
  link: (language: string) => api.post<{ url: string }>('/api/me/telegram/link', { language }),
  unlink: () => api.delete<void>('/api/me/telegram'),
}
