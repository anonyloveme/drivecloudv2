export type PdfMode = 'merge' | 'split' | 'rotate'
export const LIMIT = { files: 20, bytes: 25 * 1024 ** 2, total: 48 * 1024 ** 2, pages: 600, output: 64 * 1024 ** 2 } as const
export type Failure = 'choose' | 'limit' | 'pages' | 'format' | 'locked' | 'range' | 'angle' | 'output' | 'timeout' | 'failed'
export class PdfProblem extends Error {
  readonly code: Failure
  constructor(code: Failure) { super(code);this.code=code }
}
export function checkFiles(files: ReadonlyArray<{size:number}>, mode: PdfMode) {
  if ((!files.length || files.length > LIMIT.files) || (mode !== 'merge' && files.length !== 1)) throw new PdfProblem('choose')
  if (files.some(f => !Number.isSafeInteger(f.size) || f.size < 1 || f.size > LIMIT.bytes) || files.reduce((s,f)=>s+f.size,0)>LIMIT.total) throw new PdfProblem('limit')
}
// Explicit user order; duplicate pages are rejected rather than silently duplicated.
export function selection(input: string, count: number): number[] {
  if (!Number.isSafeInteger(count) || count < 1 || count > LIMIT.pages || input.length > 4096) throw new PdfProblem('range')
  if (!input.trim()) return Array.from({length:count}, (_,i)=>i)
  const pages: number[]=[]; const unique=new Set<number>()
  for(const token of input.split(',')) {
    const match=/^\s*([1-9]\d{0,3})(?:\s*-\s*([1-9]\d{0,3}))?\s*$/.exec(token)
    if(!match) throw new PdfProblem('range')
    const a=Number(match[1]), b=Number(match[2]??match[1])
    if(a>b || b>count) throw new PdfProblem('range')
    for(let i=a-1;i<b;i++){ if(unique.has(i))throw new PdfProblem('range'); unique.add(i);pages.push(i) }
  }
  return pages
}
export function pdfName(input: string): string {
  let stem=input.normalize('NFC').replace(/[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069<>:"/\\|?*]/g,'_').trim().replace(/\.pdf$/i,'').replace(/^[. ]+|[. ]+$/g,'')
  stem=[...stem].slice(0,100).join('').replace(/[. ]+$/g,'')
  if(!stem || /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)/i.test(stem))stem='DriveCloud-PDF'
  return stem+'.pdf'
}
