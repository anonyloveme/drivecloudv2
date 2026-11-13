import { computed, ref } from 'vue'

export type ThemeMode = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'drive-theme'

const mode = ref<ThemeMode>('system')
const systemDark = ref(false)
let initialized = false

function resolveDark(): boolean {
  if (mode.value === 'system') return systemDark.value
  return mode.value === 'dark'
}

function apply(): void {
  if (typeof document === 'undefined') return
  const dark = resolveDark()
  document.documentElement.classList.toggle('dark', dark)
  document.documentElement.style.colorScheme = dark ? 'dark' : 'light'
}

/** Call once at app boot (and safe to call again). */
export function initTheme(): void {
  if (typeof window === 'undefined') return

  const saved = localStorage.getItem(STORAGE_KEY)
  if (saved === 'light' || saved === 'dark' || saved === 'system') {
    mode.value = saved
  }

  if (!initialized) {
    initialized = true
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark.value = media.matches
    media.addEventListener('change', (event) => {
      systemDark.value = event.matches
      if (mode.value === 'system') apply()
    })
  }

  apply()
}

export function useTheme() {
  const isDark = computed(() => resolveDark())

  function setMode(next: ThemeMode): void {
    mode.value = next
    localStorage.setItem(STORAGE_KEY, next)
    apply()
  }

  function cycle(): void {
    const order: ThemeMode[] = ['light', 'dark', 'system']
    const index = order.indexOf(mode.value)
    setMode(order[(index + 1) % order.length]!)
  }

  return { mode, isDark, setMode, cycle }
}
