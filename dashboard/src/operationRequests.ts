// Only non-secret operation arguments belong here. Credentials use separate payloads.
export interface SavedOperationRequest {
  host: string; action: string; arguments: Record<string, unknown>; revision: string; key: string
  review?: {hostName: string; release: string | null; subject?: string}
}
const prefix = (operator: string) => `vidi.operations.request.${operator}.`
const valid = (value: unknown): value is SavedOperationRequest => {
  const request = value as SavedOperationRequest | null
  return !!request && typeof request === 'object' &&
    Object.keys(request).filter(key => key !== 'review').sort().join(',') === 'action,arguments,host,key,revision' &&
    ['host', 'action', 'revision', 'key'].every(key => typeof request[key as keyof SavedOperationRequest] === 'string' && String(request[key as keyof SavedOperationRequest]).length <= 128) &&
    /^[a-z_]+$/.test(request.action) && /^[a-f0-9-]{36}$/.test(request.key) &&
    !!request.arguments && typeof request.arguments === 'object' && !Array.isArray(request.arguments) &&
    (request.review === undefined || (!!request.review && Object.keys(request.review).filter(key => key !== 'subject').sort().join(',') === 'hostName,release' && typeof request.review.hostName === 'string' && request.review.hostName.length <= 80 && (request.review.subject === undefined || (typeof request.review.subject === 'string' && request.review.subject.length <= 200)) && (request.review.release === null || (typeof request.review.release === 'string' && /^v[0-9]+\.[0-9]+\.[0-9]+$/.test(request.review.release)))))
}

export function savedRequests(storage: Storage, operator: string): SavedOperationRequest[] {
  const requests: SavedOperationRequest[] = []
  for (let index = 0; index < storage.length; index++) {
    const key = storage.key(index)
    if (!key?.startsWith(prefix(operator))) continue
    const raw = storage.getItem(key)
    if (!raw || raw.length > 16384) throw new Error('Invalid saved operation request')
    const request = JSON.parse(raw)
    if (!valid(request) || key !== prefix(operator) + request.key) throw new Error('Invalid saved operation request')
    requests.push(request)
  }
  return requests
}

export function saveRequest(storage: Storage, operator: string, request: SavedOperationRequest) {
  if (!valid(request)) throw new Error('Invalid operation request')
  const data = JSON.stringify(request)
  if (data.length > 16384) throw new Error('Operation request is too large')
  const key = prefix(operator) + request.key
  const previous = storage.getItem(key)
  if (previous !== null && previous !== data) throw new Error('Saved operation request changed')
  storage.setItem(key, data)
  if (storage.getItem(key) !== data) throw new Error('Operation request could not be saved')
}

export function forgetRequest(storage: Storage, operator: string, request: SavedOperationRequest) {
  storage.removeItem(prefix(operator) + request.key)
}

export function requestBody(request: SavedOperationRequest) {
  return {host: request.host, action: request.action, arguments: request.arguments, request_key: request.key, expected_revision: request.revision}
}
