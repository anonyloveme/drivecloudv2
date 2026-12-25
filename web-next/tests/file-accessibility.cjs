const assert = require('node:assert/strict')
const fs = require('node:fs'), vm = require('node:vm'), path = require('node:path')
const ts = require('typescript')
const { parse, compileTemplate, compileScript } = require('@vue/compiler-sfc')
const root = path.join(__dirname, '../src'), read = p => fs.readFileSync(path.join(root,p),'utf8')
const dir = 'features/files/components/', t = read(dir+'FileTable.vue')
const testFiles = ['FileActionModal','CreateFolderDialog','RenameDialog','ConfirmDeleteDialog','FileGrid','FileTable','FileBreadcrumb','FileToolbar'].map(x=>dir+x+'.vue').concat(['features/files/views/FilesView.vue','features/media/views/MediaView.vue','features/share/views/SharesView.vue','features/users/views/UsersView.vue','features/trash/views/TrashView.vue','features/settings/components/PasskeysSection.vue','features/remote/components/GdriveTab.vue'])
for (const f of testFiles) {
 const s=read(f), {descriptor,errors}=parse(s,{filename:f});assert.deepEqual(errors,[],f)
 const bindings=compileScript(descriptor,{id:'qa'}).bindings
 assert.deepEqual(compileTemplate({id:'qa',source:descriptor.template.content,filename:f,compilerOptions:{bindingMetadata:bindings}}).errors,[],f)
}
for (const n of ['CreateFolderDialog','RenameDialog','ConfirmDeleteDialog']) {
 const s=read(dir+n+'.vue');assert.ok(s.includes('FileActionModal :open="open"'));assert.ok(s.includes(':aria-label="t(\'close\')"'));assert.ok(s.includes('autofocus'));assert.ok(!s.includes('setTimeout'))
}
const m=read(dir+'FileActionModal.vue');assert.ok(m.includes('el.showModal()') && m.includes('el.close()') && m.includes('@cancel.prevent=') && m.includes(':aria-label="title"'))
assert.ok(t.includes('role="menu"')&&t.includes('role="menuitem"')&&t.includes('aria-haspopup="menu"'))
assert.ok(t.includes('<button type="button" :aria-label="file.filename"')&&read(dir+'FileGrid.vue').includes('<button type="button" :aria-label="file.filename"'))
const src=t.slice(t.indexOf('function onMenuKey('),t.indexOf('function onContextAction('))
const js=ts.transpileModule(src,{compilerOptions:{target:ts.ScriptTarget.ES2020}}).outputText
const doc={activeElement:null}, items=[0,1,2].map(i=>({i,focus(){doc.activeElement=this}}))
const ctx={document:doc,menuEl:{value:{querySelectorAll:()=>items}},restored:0,restoreMenuFocus(){ctx.restored++;doc.activeElement=null}}
vm.createContext(ctx);vm.runInContext(js,ctx)
const key=k=>{const e={key:k,defaultPrevented:false,preventDefault(){this.defaultPrevented=true},stopPropagation(){}};ctx.onMenuKey(e);return e}
items[0].focus();assert.ok(key('ArrowUp').defaultPrevented);assert.equal(doc.activeElement,items[2]);key('ArrowDown');assert.equal(doc.activeElement,items[0]);key('End');assert.equal(doc.activeElement,items[2]);key('Home');assert.equal(doc.activeElement,items[0]);assert.ok(key('Escape').defaultPrevented);assert.equal(ctx.restored,1);assert.equal(key('Tab').defaultPrevented,false);assert.equal(ctx.restored,2)
const bc=read(dir+'FileBreadcrumb.vue'),tb=read(dir+'FileToolbar.vue');assert.ok(bc.includes(':aria-current=')&&bc.includes('overflow-x-auto')&&bc.includes(':aria-label="t(\'files.my_files\')"'));for(const mode of ['list','grid'])assert.ok(tb.includes(':aria-pressed="viewMode === \''+mode+'\'"'));assert.equal(tb.split('h-11 w-11 sm:h-7 sm:w-7').length-1,2)
for(const f of ['features/media/views/MediaView.vue','features/share/views/SharesView.vue','features/users/views/UsersView.vue'])assert.ok(read(f).includes(':aria-label="t(\'refresh\')"'))
for(const f of [dir+'FileTable.vue','features/trash/views/TrashView.vue','features/users/views/UsersView.vue'])assert.ok(read(f).includes('toLocaleDateString(locale.value,'))
assert.ok(read('features/settings/components/PasskeysSection.vue').includes('toLocaleDateString(locale)'))
assert.notEqual(new Date('2026-12-25T12:00:00Z').toLocaleDateString('vi',{year:'numeric',month:'short',day:'numeric'}),new Date('2026-12-25T12:00:00Z').toLocaleDateString('en',{year:'numeric',month:'short',day:'numeric'}))
console.log('PASS: 15 SFC compile, native dialog semantics, keyboard menu navigation & restoration, VI/EN dates, mobile controls and names')
