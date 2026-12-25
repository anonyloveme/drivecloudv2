import type {Grid,Plan,PDFResult} from './types.mjs';
export function browserMeasure(): (s:string)=>number;
export function makePdf(grid:Grid,plan:Plan,pdf:typeof import('@cantoo/pdf-lib'),opts?:{signal?:AbortSignal;onProgress?:(current:number,total:number)=>void}):Promise<PDFResult>;
