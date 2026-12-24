import { createApp } from 'vue'
import App from './App.vue'
import router from './router'
import { useToast } from './composables/useToast'
import BaseIcon from './components/BaseIcon.vue'
import { LogClientError } from '../bindings/ai-tutor/internal/app/app.js'
import './style.css'
import './assets/shared.css'
import 'katex/dist/katex.min.css'

const app = createApp(App)
app.component('BaseIcon', BaseIcon)
app.use(router)

function reportClientError(source, err) {
  try {
    const message = err?.message || String(err)
    const stack = err?.stack ? String(err.stack) : ''
    const res = LogClientError?.(source, message, stack)
    if (res && typeof res.catch === 'function') {
      res.catch(() => {})
    }
  } catch {
    // Ignore when Wails bindings are unavailable
  }
}

// ponytail: catch unhandled runtime errors globally into toast
const { showError } = useToast()
app.config.errorHandler = (err) => {
  console.error('[GLOBAL_ERROR]', err)
  showError(err?.message || String(err), 'Runtime Error')
  reportClientError('vue:errorHandler', err)
}
window.addEventListener('unhandledrejection', (event) => {
  console.error('[UNHANDLED_REJECTION]', event.reason)
  showError(event.reason?.message || String(event.reason), 'Unhandled Error')
  reportClientError('window:unhandledrejection', event.reason)
})

app.mount('#app')
