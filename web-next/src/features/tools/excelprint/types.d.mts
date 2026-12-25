export interface OfficeSheet { name:string;path:string;height:number }
export interface OfficeInfo { ext:'xlsx'|'docx';files:Record<string,Uint8Array>;docs:Record<string,Document>;sheets:OfficeSheet[];cells:number;rows:number }
export interface Grid {sheet:string;loR:number;loC:number;rows:number;cols:number;colWidths:number[];values:string[][];count:number;range:string}
export interface Plan {rows:{lines:string[][];height:number}[];pages:{start:number;end:number}[];pageW:number;pageH:number;scale:number;lineHeight:number;fontPt:number;totalW:number;totalH:number;colWidths:number[]}
export type Options={mode:'one'|'width';orient:'portrait'|'landscape'}
export interface PDFResult {data:Uint8Array;preview:Blob;pages:number;rendered:number}
