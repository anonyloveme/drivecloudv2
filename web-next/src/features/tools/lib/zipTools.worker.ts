import { createZip, extractOne, inspectZip, ZIP_LIMITS, ZipError, type ZipSource } from './zipTools'
export type ZipJob =
  | { kind: 'create'; sources: ZipSource[]; compress: boolean }
  | { kind: 'inspect'; archive: File }
  | { kind: 'extract'; archive: File; path: string }
self.onmessage = async ({ data }: MessageEvent<ZipJob>) => {
  try {
    if (data.kind === 'create') {
      const blob = await createZip(data.sources, data.compress, (done,total) => self.postMessage({ kind:'progress',done,total }))
      self.postMessage({ kind:'result', blob }); return
    }
    if (data.archive.size > ZIP_LIMITS.archive) throw new ZipError('limit')
    const bytes = new Uint8Array(await data.archive.arrayBuffer())
    if (data.kind === 'inspect') self.postMessage({kind:'index', entries:inspectZip(bytes).map(({path,directory,size}) => ({path,directory,size}))})
    else {
      const out = await extractOne(bytes, data.path)
      self.postMessage({ kind:'result', blob:new Blob([out],{type:'application/octet-stream'}) })
    }
  } catch (e) { self.postMessage({kind:'error', code:e instanceof ZipError ? e.code : 'read'}) }
}
