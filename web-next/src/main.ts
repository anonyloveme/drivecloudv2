import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { VueQueryPlugin } from '@tanstack/vue-query'
import { queryClient } from './shared/lib/queryClient'
import { createI18n } from 'vue-i18n'
import App from './App.vue'
import { router } from './app/router'
import { initTheme } from './shared/composables/useTheme'
import './style.css'

import vi from './locales/vi.json'
import en from './locales/en.json'
import ja from './locales/ja.json'
import ru from './locales/ru.json'
import zh from './locales/zh.json'
import ar from './locales/ar.json'
import hi from './locales/hi.json'
import km from './locales/km.json'

const enabledLocales = ['vi', 'en', 'ja', 'ru', 'zh', 'ar', 'hi', 'km']
const storedLocale = localStorage.getItem('locale')
const savedLocale = storedLocale && enabledLocales.includes(storedLocale) ? storedLocale : 'vi'

const i18n = createI18n({
  legacy: false,
  locale: savedLocale,
  fallbackLocale: 'en',
  messages: { vi, en, ja, ru, zh, ar, hi, km },
})

document.documentElement.lang = savedLocale
if (savedLocale === 'ar') {
  document.documentElement.setAttribute('dir', 'rtl')
}

// Apply the saved light/dark/system preference before first paint.
initTheme()

const app = createApp(App)

app.use(createPinia())
app.use(router)
app.use(VueQueryPlugin, { queryClient })
app.use(i18n)

app.mount('#app')
