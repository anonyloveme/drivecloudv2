export function formatHomeBytes(bytes: number, locale: string) {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  if (!bytes) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  const index = Math.max(0, Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024))))
  return new Intl.NumberFormat(locale, { maximumFractionDigits: index ? 1 : 0 }).format(bytes / 1024 ** index) + ' ' + units[index]
}

export function formatHomeDate(date: string, locale: string) {
  const value = new Date(date)
  return Number.isNaN(value.getTime()) ? '—' : new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(value)
}

export function formatDay(date: string, locale: string) {
  const value = new Date(date + 'T00:00:00Z')
  return Number.isNaN(value.getTime()) ? '—' : new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(value)
}
