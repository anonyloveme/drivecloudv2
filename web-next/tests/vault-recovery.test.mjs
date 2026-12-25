import {test} from 'node:test'
import assert from 'node:assert/strict'
import {parseVaultAsset,isDeletable,isDownloadable,vaultErrorCode} from '../src/features/tools/lib/vaultContracts.ts'
const fixture={id:'00000000-0000-4000-8000-000000000001',name:'fixture.txt',mime:'text/plain',size:3,sha256:'a'.repeat(64),state:'ready',received:3,stored:3,created_unix:1,updated_unix:2}
test('recovered verified original can download, not delete; fingerprint never projected',()=>{
 const a=parseVaultAsset({...fixture,deletion_blocked:true,recovery_fingerprint:'private',message_id:123})
 assert.equal(a.deletion_blocked,true)
 assert.equal(isDownloadable(a.state),true)
 assert.equal(isDeletable(a.state,a.deletion_blocked),false)
 assert.ok(!('recovery_fingerprint' in a))
 assert.ok(!('message_id' in a))
 assert.throws(()=>parseVaultAsset({...fixture,deletion_blocked:'true'}))
 assert.equal(isDeletable('ready',parseVaultAsset(fixture).deletion_blocked),true)
 assert.equal(vaultErrorCode({status:409,body:{error:'recovered_filename_deletion_blocked'}}),'recovered_filename_deletion_blocked')
})
