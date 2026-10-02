// @vitest-environment jsdom
import {mount,flushPromises} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {createRouter,createMemoryHistory} from 'vue-router'
import {reactive} from 'vue'
import {describe,it,expect,vi,beforeEach} from 'vitest'
import {relatedLogs,stageSymbols} from './blackbox'
import DeviceDeveloper from './components/DeviceDeveloper.vue'
import OperationsNav from './components/OperationsNav.vue'
import DeviceBlackboxView from './views/DeviceBlackboxView.vue'

const auth=reactive({effectiveRole:'dev',impersonateUser:null as null|object})
vi.mock('./stores/auth',()=>({useAuthStore:()=>auth}))
vi.mock('./api',()=>({default:{get:vi.fn()}}))
import api from './api'
const id='12345678-1234-4234-8234-123456789abc'
function i18n(){return createI18n({legacy:false,locale:'en',messages:{en:{}}})}
async function routerAt(path:string){const router=createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{template:'<div />'}},{path:'/operations/blackbox/device/:deviceId',component:DeviceBlackboxView}]});await router.push(path);await router.isReady();return router}
beforeEach(()=>{auth.effectiveRole='dev';auth.impersonateUser=null;vi.clearAllMocks()})

describe('Device Blackbox',()=>{
  it.each([['dev',false,true],['teacher',false,false],['teacher',true,false],['dev',true,false]] as const)('developer shortcuts honor effective identity %s/%s',async(role,impersonated,visible)=>{
    auth.effectiveRole=role;auth.impersonateUser=impersonated?{}:null
    const wrapper=mount(DeviceDeveloper,{props:{deviceId:id,udid:'test-udid'},global:{plugins:[i18n(),await routerAt('/devices/'+id)]}})
    expect(wrapper.text().includes('Copy device ID')).toBe(visible)
    expect(wrapper.text().includes(id)).toBe(visible)
    if(visible)expect(wrapper.findAll('a').some(link=>link.attributes('href')==='/operations/blackbox/device/'+id)).toBe(true)
  })
  it('puts Blackbox and Logs immediately after Overview',async()=>{
    const wrapper=mount(OperationsNav,{global:{plugins:[i18n(),await routerAt('/operations')]}})
    expect(wrapper.findAll('a').slice(0,3).map(item=>item.text())).toEqual(['Overview','Device Blackbox','Logs'])
  })
  it('prefills related logs with a bounded window and exact correlation',()=>{
    const link=relatedLogs(id,'2026-01-01T12:00:00Z','core',{message_id:'m1',command_uuid:id,password:'excluded'})
    expect(link.path).toBe('/operations/logs')
    expect(Number(link.query.until)-Number(link.query.since)).toBe(1200)
    expect(link.query).toMatchObject({device_id:id,service:'core',message_id:'m1',command_uuid:id})
    expect(link.query).not.toHaveProperty('password')
    expect(stageSymbols).toEqual({confirmed:'✓',failed:'✗',unknown:'?'})
  })
  it('searches by name and links to the selected device',async()=>{
    vi.mocked(api.get).mockResolvedValue({data:{data:{items:[{id,student_name:'Hasan',name:'iPad',platform:'ios',model:'iPad15,7'}],next:null}}})
    const wrapper=mount(DeviceBlackboxView,{global:{plugins:[i18n(),await routerAt('/operations/blackbox')]}})
    await flushPromises();await wrapper.get('input').setValue('Hasan');await wrapper.get('form').trigger('submit');await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/dev/blackbox/devices',{params:{q:'Hasan'}})
    expect(wrapper.text()).toContain('Hasan')
    expect(wrapper.findAll('a').some(link=>link.attributes('href')==='/operations/blackbox/device/'+id)).toBe(true)
  })
  it('renders recorded timeline, decision evidence and all three chain statuses',async()=>{
    vi.mocked(api.get).mockImplementation(async(url)=>{
      const result=url.endsWith('/timeline')?{items:[{key:'dns:1',occurred_at:'2026-01-01T12:00:00Z',service:'core',event_type:'dns.persisted',source_record_type:'dns_logs',source_record_id:'1',evidence:{blocked:false}}],next:null}:
      url.endsWith('/chain')?{stages:['confirmed','failed','unknown'].map((status,index)=>({key:String(index),label:status,service:'core',status,evidence:null}))}:
      url.includes('/incidents/')?{snapshots:[{id:1,occurred_at:'2026-01-01T12:00:00Z',details:{rule:'dns_missing',rule_version:2,observed_values:{last_dns_at:null},rule_configuration:{attention_after:64800}}}]}:
      {device:{id,udid:'test-udid',student_id:'student',student_name:'Hasan',platform:'ios',name:'iPad',enrolled_at:'2026-01-01T12:00:00Z'},incidents:[{id:'issue',type:'dns_missing',state:'active',teacher_severity:'warning'}]}
      return {data:{data:result}}
    })
    const wrapper=mount(DeviceBlackboxView,{global:{plugins:[i18n(),await routerAt('/operations/blackbox/device/'+id)]}})
    await flushPromises()
    expect(wrapper.text()).toContain('dns.persisted')
    for(const status of ['✓ confirmed','✗ failed','? unknown'])expect(wrapper.text()).toContain(status)
    await wrapper.findAll('button').find(button=>button.text().includes('dns_missing'))!.trigger('click');await flushPromises()
    expect(wrapper.text()).toContain('Why was this issue raised?')
    expect(wrapper.text()).toContain('64800')
    expect(wrapper.text()).toContain('Raw evidence')
  })
  it('keeps the 30-day timeline within the API limit despite request latency',async()=>{
    vi.mocked(api.get).mockImplementation(async(url,config)=>{
      if(url.endsWith('/timeline')){
        const {since,until}=config!.params as {since:string,until?:string}
        const serverEnd=until?Date.parse(until):Date.now()+100
        if(serverEnd-Date.parse(since)>30*86400000)throw new Error('Time range exceeds 30 days')
        return {data:{data:{items:[],next:null}}}
      }
      return {data:{data:url.endsWith('/chain')?{stages:[]}:{device:{id,student_name:'Hasan',platform:'ios'},incidents:[]}}}
    })
    const wrapper=mount(DeviceBlackboxView,{global:{plugins:[i18n(),await routerAt('/operations/blackbox/device/'+id)]}})
    await flushPromises()
    await wrapper.get('select').setValue('30');await flushPromises()
    expect(wrapper.text()).not.toContain('Could not load diagnostics.')
    expect(api.get).toHaveBeenLastCalledWith(`/dev/blackbox/devices/${id}/timeline`,{params:{since:expect.any(String),until:expect.any(String)}})
    wrapper.unmount()
  })
})
