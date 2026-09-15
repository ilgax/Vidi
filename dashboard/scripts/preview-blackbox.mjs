// Explicit sample evidence for the local-only UI preview.
export function blackboxPreview(path, url, send, ago) {
  if (!path.startsWith('/dev/blackbox')) return false
  const device = {
    id: '12345678-1234-4234-8234-123456789abc', student_id: 'abcdefab-1234-4234-8234-123456789abc',
    student_name: 'Hasan Yılmaz', name: 'School iPad', platform: 'ios', model: 'iPad15,7', os_version: '26.0',
    udid: 'SAMPLE-00008120-00064D463C020032', enrolled_at: ago(1800), removed_at: null,
    management_ready_at: ago(1798), last_management_checkin: ago(1), last_dns_at: null,
    last_private_relay_attempt_at: null, last_ip: '192.0.2.10', last_ip_type: 'residential', last_asn: 'AS64500',
  }
  const observed = {last_dns_at:null, last_management_checkin:ago(2), device_removed:false, management_active:true}
  const details = {rule:'dns_missing', rule_version:2, observed_elapsed_seconds:64860, observed_values:observed,
    rule_configuration:{warning_after:21600, attention_after:64800, critical_after:0}, source_service:'core'}
  if (path === '/dev/blackbox/devices') send({items: !url.searchParams.get('q') || /hasan|ipad|1234|sample/i.test(url.searchParams.get('q')) ? [device] : [], next:null})
  else if (path.endsWith('/timeline')) send({items:[
    {key:'blackbox:1',occurred_at:ago(1),service:'core',category:'management',event_type:'management.contact',source_record_type:'devices',source_record_id:device.id,evidence:{last_management_checkin:ago(1)}},
    {key:'incident:1',occurred_at:ago(12),service:'core',category:'incidents',event_type:'raised',source_record_type:'incident_events',source_record_id:'1',evidence:{rule:'dns_missing',attention_after:64800}},
  ],next:null})
  else if (path.endsWith('/chain')) send({stages:[
    {key:'profile',label:'Enrollment profile generated with identity link',service:'core',status:'confirmed',evidence:{occurred_at:ago(1800),source:'device_blackbox_events',source_record_id:'21'}},
    {key:'signing',label:'Profile signing',service:'core',status:'failed',evidence:{occurred_at:ago(1800),source:'device_blackbox_events',source_record_id:'22',error_category:'signing_failed'}},
    {key:'contact',label:'Recent management contact',service:'mdm',status:'confirmed',evidence:{occurred_at:ago(1),source:'devices.last_management_checkin'}},
    {key:'proxy',label:'DoH request reached proxy',service:'proxy',status:'unknown',evidence:null},
    {key:'auth',label:'DNS request authenticated',service:'dns',status:'unknown',evidence:null},
    {key:'persistence',label:'DNS observation persisted',service:'core',status:'unknown',evidence:null},
  ]})
  else if (path.includes('/incidents/')) send({snapshots:[{id:1,occurred_at:ago(12),details}]})
  else if (path.includes('/diagnostics/')) send({source:'devices',evidence:observed})
  else send({device,incidents:[{id:'sample-incident',type:'dns_missing',requires_attention:true,state:'active',teacher_severity:'warning',first_seen_at:ago(12),last_seen_at:ago(1)}]})
  return true
}
