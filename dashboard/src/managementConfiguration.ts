export interface InputValue {status: string; value?: string}
export interface ManagementInput {
  key: string; type: string; owner: string; source: string; workflow: string; restart: string
  dependencies: string[]; sensitive: boolean; saved: InputValue; loaded: InputValue; comparison: string
}
export interface ManagementInventory {
  format: 1; scope: string; observed_at: number; inputs: ManagementInput[]
  sources: {name: string; status: string; permissions?: string}[]
  assets: {name: string; status: string; permissions?: string}[]; unrecognized_count: number
}
