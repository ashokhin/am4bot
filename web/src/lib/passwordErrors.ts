import { ApiError } from '../api/client'

// passwordChangeErrorKey maps a failed PUT /api/me/password to the i18n
// key of the message to show: the server answers 403 for a wrong current
// password and 400 with its own wording for a new password that breaks
// the length rules (see auth.ValidateNewPassword on the Go side).
export function passwordChangeErrorKey(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 403) {
      return 'settings.errors.wrongCurrentPassword'
    }

    if (err.status === 400 && err.message.includes('at least')) {
      return 'settings.errors.passwordTooShort'
    }

    if (err.status === 400 && err.message.includes('at most')) {
      return 'settings.errors.passwordTooLong'
    }
  }

  return 'settings.errors.passwordChangeFailed'
}
