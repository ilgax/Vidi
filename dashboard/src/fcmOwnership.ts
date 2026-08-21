export function shouldDisplayForegroundNotification(
  currentUserID: string | null,
  recipientUserID?: string,
): boolean {
  if (!currentUserID) return false
  return !recipientUserID || recipientUserID === currentUserID
}
