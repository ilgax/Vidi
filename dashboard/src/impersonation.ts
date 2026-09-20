export function storedTeacherImpersonationId(): string | null {
  const id = localStorage.getItem('impersonate_id')
  const rawUser = localStorage.getItem('impersonate_user')
  if (!id || !rawUser) return null

  try {
    const user = JSON.parse(rawUser) as { id?: unknown; role?: unknown }
    return user.id === id && user.role === 'teacher' ? id : null
  } catch {
    return null
  }
}
