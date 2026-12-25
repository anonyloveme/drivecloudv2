import type {OfficeInfo} from './types.mjs';
export const LIM:Readonly<{bytes:number;expanded:number;member:number;members:number;sheets:number;cells:number;pages:number;out:number}>;
export function validateOffice(bytes:Uint8Array,ext:'xlsx'|'docx',ff:typeof import('fflate'),env?:typeof globalThis):OfficeInfo;
