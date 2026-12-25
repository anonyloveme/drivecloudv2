const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const { parse } = require('@vue/compiler-sfc')

const root = path.join(__dirname, '..')
const read = (file) => fs.readFileSync(path.join(root, 'src', file), 'utf8')
const files = ["app/layouts/AppLayout.vue","app/layouts/AppSidebar.vue","app/layouts/AppTopbar.vue","features/home/views/HomeView.vue","features/home/views/ActivityView.vue","features/tools/views/Base64ToolView.vue","features/settings/views/SettingsView.vue","features/settings/components/AccountSection.vue","features/files/views/FilesView.vue","features/files/components/FileGrid.vue","features/media/views/MediaView.vue","shared/components/PageHero.vue","features/remote/views/RemoteView.vue","features/remote/components/UrlUploadTab.vue","features/remote/components/YtdlpTab.vue","features/remote/components/TorrentTab.vue","features/remote/components/GdriveTab.vue","features/settings/components/BotPoolSection.vue","features/settings/components/S3Section.vue","features/settings/components/PasskeysSection.vue","features/settings/components/UploadAPISection.vue","features/share/views/SharesView.vue","features/users/views/UsersView.vue","features/trash/views/TrashView.vue"]
for (const file of files) assert.equal(parse(read(file)).errors.length, 0, file)
const en = JSON.parse(read('locales/en.json')).workspace_ui
const vi = JSON.parse(read('locales/vi.json')).workspace_ui
assert.deepEqual(Object.keys(en).sort(), Object.keys(vi).sort())
for (const file of files) {
  for (const m of read(file).matchAll(/t\(['"]workspace_ui\.([\w]+)['"]/g)) assert.ok(en[m[1]] && vi[m[1]], m[1])
}
const layout = read('app/layouts/AppLayout.vue')
const sidebar = read('app/layouts/AppSidebar.vue')
const topbar = read('app/layouts/AppTopbar.vue')
assert.ok(layout.includes('z-[70]') && sidebar.includes('z-[80]'))
assert.ok(layout.includes(':inert="mobileSidebarOpen"') && sidebar.includes(':inert="mobile && !mobileOpen"'))
assert.ok(layout.includes('desktopLayout && sidebarCollapsed') && layout.includes('mobile-navigation-close'))
assert.ok(sidebar.includes("event.key === 'Escape'") && sidebar.includes("event.key !== 'Tab'"))
assert.ok(topbar.includes('mobile-navigation-button') && topbar.includes('!size-11'))
const home = read('features/home/views/HomeView.vue')
assert.ok(home.includes('workspace-fluid') && home.includes('workspace-quick-grid'))
assert.ok(home.includes('workspace-content-pair') && home.includes('workspace-storage-split'))
assert.equal((home.match(/:to="\{ name: 'files' \}"/g) || []).length, 2)
assert.ok(home.indexOf("t('nav.my_files')") < home.indexOf("t('smart.quick.title')"))
for (const file of ['features/home/views/ActivityView.vue','features/settings/views/SettingsView.vue','features/tools/views/Base64ToolView.vue']) {
  const source = read(file)
  assert.ok(source.includes('workspace-fluid'), file)
  assert.ok(!/mx-auto[^"\n]*max-w-[67]xl/.test(source), 'Centered workspace cap remains: ' + file)
}
for (const file of ['features/remote/components/UrlUploadTab.vue','features/remote/components/GdriveTab.vue','features/remote/components/TorrentTab.vue','features/remote/components/YtdlpTab.vue']) {
  assert.ok(read(file).includes('w-full min-w-0'))
  assert.ok(!read(file).includes('max-w-xl'), file)
}
assert.ok(read('features/remote/views/RemoteView.vue').includes('workspace-remote-grid'))
assert.ok(read('features/files/components/FileGrid.vue').includes('workspace-file-grid'))
assert.ok(read('features/media/views/MediaView.vue').includes('workspace-media-grid'))
assert.ok(read('features/trash/views/TrashView.vue').includes('workspace-trash-row'))
assert.ok(!read('features/trash/views/TrashView.vue').includes('grid-template-columns: 28px 1fr 100px'))
const css = read('style.css')
assert.match(css, /\.workspace-fluid\s*\{[^}]*width: 100%;[^}]*max-width: none;/)
assert.match(css, /\.workspace-content-pair\s*\{[^}]*align-items: start;/)
assert.match(css, /\.workspace-file-grid, \.workspace-media-grid\s*\{[^}]*repeat\(auto-fill/)
assert.match(css, /\.workspace-quick-grid\s*\{[^}]*repeat\(auto-fit/)
console.log('PASS: ' + files.length + ' Vue SFCs, ' + Object.keys(en).length + ' paired navigation keys, fluid page caps, accessible drawer stacking and focus, My Files links, adaptive grids, remote layout, mobile Trash rows. Browser viewport tests still required.')
