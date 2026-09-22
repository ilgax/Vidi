// @vitest-environment jsdom
import {afterEach, expect, it, vi} from 'vitest'
import {shallowRef} from 'vue'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import DeviceOperationStatus from './DeviceOperationStatus.vue'
import en from '../i18n/locales/en.json'
import tr from '../i18n/locales/tr.json'
const fixture=vi.hoisted(()=>({operation:{} as any,error:null as unknown}))
vi.mock('../composables/useDeviceOperations',()=>({useDeviceOperations:()=>({snapshot:shallowRef({operations:[fixture.operation]}),error:shallowRef(fixture.error)})}))
afterEach(()=>{fixture.error=null})
it.each(['en','tr'] as const)('does not invent a device response for server-only lock clearing (%s)',locale=>{
 fixture.operation={protocol_version:1,operation_id:'op_00000000000000000000000000000001',device_id:'dvc_fixture',kind:'lock',version:2,state:'responded_without_verification',terminal:true,result_code:'desired_state_cleared',evidence:'server_state',accepted_at:'2026-09-22T12:00:00Z',updated_at:'2026-09-22T12:00:01Z',expires_at:null}
 const w=mount(DeviceOperationStatus,{props:{deviceId:'dvc_fixture',kind:'lock'},global:{plugins:[createI18n({legacy:false,locale,messages:{en,tr}})]}})
 expect(w.text()).toContain(locale==='en'?'Lock request cleared on the server. This does not remotely unlock the iPad.':'Kilit isteği sunucuda temizlendi. Bu işlem iPad’in kilidini uzaktan açmaz.')
 expect(w.text()).not.toContain(locale==='en'?'Device responded':'Cihaz yanıtladı');w.unmount()
})

const cases = [
  {kind: 'lock', state: 'responded_without_verification', result_code: 'command_acknowledged', evidence: 'os_acknowledgement', key: 'lock_acknowledged'},
  {kind: 'lock', state: 'responded_without_verification', result_code: 'desired_revision_applied', evidence: 'device_report', key: 'lock_reported'},
  {kind: 'dns_retry', state: 'responded_without_verification', result_code: 'still_degraded', evidence: 'device_report', key: 'dns_degraded'},
  {kind: 'ios_profile_repair', state: 'verifying', evidence: 'os_acknowledgement', key: 'profile_pending'},
  {kind: 'ios_profile_repair', state: 'verified', result_code: 'profile_observed', evidence: 'os_acknowledgement', key: 'unconfirmed'},
  {kind: 'lock', state: 'verified', evidence: 'future_evidence', key: 'unconfirmed'},
] as const
for (const locale of ['en', 'tr'] as const) {
  it.each(cases)(`renders evidence-specific $key without false success (${locale})`, value => {
    fixture.operation = {protocol_version: 1, operation_id: 'op_00000000000000000000000000000001', device_id: 'dvc_fixture', version: 2, terminal: value.state !== 'verifying', accepted_at: '2026-09-22T12:00:00Z', updated_at: '2026-09-22T12:00:01Z', expires_at: null, ...value}
    fixture.error = new Error('Read unavailable')
    const messages = {en, tr}
    const w = mount(DeviceOperationStatus, {props: {deviceId: 'dvc_fixture', kind: value.kind}, global: {plugins: [createI18n({legacy: false, locale, messages})]}})
    expect(w.text()).toContain(messages[locale].device_operations.results[value.key])
    expect(w.text()).toContain(messages[locale].device_operations.read_failed)
    expect(w.text()).toContain(new Date(fixture.operation.accepted_at).toLocaleString())
    expect(w.text()).not.toContain(messages[locale].device_operations.states.verified)
    expect(w.text()).not.toContain(messages[locale].device_operations.states.responded_without_verification)
    w.unmount()
  })
}
