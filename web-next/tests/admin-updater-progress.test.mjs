import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {updateMilestone,isHostOnly207} from '../src/features/settings/components/updateProgress.ts'
const actual=(phase,overrides={})=>updateMilestone({authenticatedPhase:phase,currentStatus:true,completeMatchesInstalled:false,...overrides})
test('only durable real update phases advance a milestone, completion requires matching installed identity',()=>{
 const phases=['accepted','preparing','maintenance_pending','draining','stop_pending','snapshot_pending','trial_pending','activate_pending','open_pending']
 const values=phases.map(x=>actual(x).percent)
 assert.equal(values[0],0);assert(values.every((v,i)=>v<100&&(i===0||v>values[i-1])))
 assert.equal(actual('complete'),null)
 assert.deepEqual(actual('complete',{completeMatchesInstalled:true}),{percent:100,lowerBound:false})
 assert.equal(actual('complete',{completeMatchesInstalled:true,currentStatus:false}),null)
 for(const p of ['rollback_pending','rolled_back','blocked','manual_recovery','manual_forward','unknown','constructor'])assert.equal(actual(p),null)
})
test('public maintenance offers lower bounds only never completion or stale private success',()=>{
 for(const [p,n] of Object.entries({preparing:0,saving:50,checking:60,switching:70}))assert.deepEqual(actual('complete',{maintenancePhase:p,completeMatchesInstalled:true,currentStatus:false}),{percent:n,lowerBound:true})
 for(const p of ['waiting','complete','unknown','constructor'])assert.equal(actual('complete',{maintenancePhase:p,completeMatchesInstalled:true}),null)
 assert.equal(actual('accepted',{currentStatus:false}),null)
})
test('host-only release explanation tied to exact signed note and identity',()=>{
 const c={version:'2.0.7',sequence:7,notes:['Host-only compatibility release; not applicable to installed DriveCloud 2.0.2 runtime.']}
 assert(isHostOnly207(c));assert(!isHostOnly207({...c,sequence:8}));assert(!isHostOnly207({...c,notes:['host only']}))
 const s=readFileSync(new URL('../src/features/settings/components/UpdateSection.vue',import.meta.url),'utf8')
 assert(s.includes('Phiên bản ứng dụng đang chạy'));assert(s.includes('Bản phát hành đã xác minh'))
 assert(s.includes('view.value?.can_apply?view.value.candidate:null'));assert(s.includes('view.candidate.notes'))
 assert(s.includes('!busy.value&&!error.value&&!waiting.value&&!monitoringMaintenance.value'))
 assert(s.includes('lastConfirmedVersion=computed(()=>busy.value||'))
 assert(s.includes('view?.transaction&&!error&&!busy'))
})
