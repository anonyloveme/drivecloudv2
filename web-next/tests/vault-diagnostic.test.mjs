import {test} from 'node:test'
import assert from 'node:assert/strict'
import {VAULT_DIAGNOSTICS,vaultDiagnosticCode} from '../src/features/tools/lib/vaultContracts.ts'
test('only static known-ID reconciliation diagnostic enums can surface',()=>{
 for(const d of VAULT_DIAGNOSTICS) assert.equal(vaultDiagnosticCode({body:{error:'reconciliation_required',diagnostic:d}}),d)
 for(const d of [null,{},'private message text','<script>alert(1)</script>','id:123456','rpc_token_foo']) assert.equal(vaultDiagnosticCode({body:{error:'reconciliation_required',diagnostic:d}}),null)
 assert.equal(vaultDiagnosticCode({body:{error:'asset_not_found',diagnostic:'mime_mismatch'}}),null)
 assert.equal(vaultDiagnosticCode({diagnostic:'mime_mismatch'}),null)
})
