export interface DeviceDisplayFields {
  name?: string | null
  model?: string | null
  udid?: string | null
  id?: string | null
}
function clean(value?: string | null): string {
  return value?.trim() ?? ''
}

export function deviceDisplayName(device: DeviceDisplayFields): string {
  const name = clean(device.name)
  const model = clean(device.model)
  if (name && model && name.toLocaleLowerCase() !== model.toLocaleLowerCase()) {
    return `${name} · ${model}`
  }
  return name || model || clean(device.udid) || clean(device.id)
}
