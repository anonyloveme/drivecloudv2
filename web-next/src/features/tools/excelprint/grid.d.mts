import type {Grid,Plan,OfficeInfo,Options} from './types.mjs';
export const G:Readonly<Record<string,number>>;
export function gridFromOffice(info:OfficeInfo,sheetPath:string,range:string,locale?:string):Grid;
export function planGrid(grid:Grid,options:Options,measure:(s:string)=>number):Plan;
