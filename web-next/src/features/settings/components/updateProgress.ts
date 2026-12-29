// No elapsed-time or byte estimate is available in the stock wire view.
// Values denote completion of durable milestones, not a weighted time estimate.
// The public maintenance adapter deliberately coalesces phases; its values
// are only lower bounds and can never attest completion or installed identity.
const privateMilestones: Readonly<Record<string, number>> = Object.freeze({
  accepted: 0, preparing: 10, maintenance_pending: 20, draining: 30,
  stop_pending: 40, snapshot_pending: 50, trial_pending: 60,
  activate_pending: 70, open_pending: 90,
})
const maintenanceLowerBounds: Readonly<Record<string, number>> = Object.freeze({
  preparing: 0, saving: 50, checking: 60, switching: 70,
})
const exactHostOnlyNote = 'Host-only compatibility release; not applicable to installed DriveCloud 2.0.2 runtime.'
export function isHostOnly207(candidate: {sequence:number; version:string; notes?:string[]}): boolean {
  return candidate.sequence === 7 && candidate.version === '2.0.7' && Array.isArray(candidate.notes) && candidate.notes.includes(exactHostOnlyNote)
}
export function updateMilestone(input: {
  authenticatedPhase?: string; maintenancePhase?: string; currentStatus: boolean; completeMatchesInstalled: boolean
}): {percent:number; lowerBound:boolean}|null {
  if (input.maintenancePhase) {
    const value=maintenanceLowerBounds[input.maintenancePhase]
    if (!Object.prototype.hasOwnProperty.call(maintenanceLowerBounds, input.maintenancePhase) || typeof value !== 'number') return null
    return {percent:value, lowerBound:true}
  }
  if (!input.currentStatus || !input.authenticatedPhase) return null
  if (input.authenticatedPhase === 'complete') {
    return input.completeMatchesInstalled ? {percent:100,lowerBound:false} : null
  }
  const value=privateMilestones[input.authenticatedPhase]
  if (!Object.prototype.hasOwnProperty.call(privateMilestones, input.authenticatedPhase) || typeof value !== 'number') return null
  return {percent:value, lowerBound:false}
}
