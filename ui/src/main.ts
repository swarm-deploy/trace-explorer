import { createApp } from 'vue'
import { SwarmUI } from '@swarm-deploy/uikit'
import '@fontsource-variable/inter/index.css'
import '@swarm-deploy/uikit/style.css'
import './style.css'
import App from './App.vue'

const theme = matchMedia('(prefers-color-scheme: dark)')
function applyTheme() {
  document.documentElement.dataset.theme = theme.matches ? 'dark' : 'light'
}
applyTheme()
theme.addEventListener('change', applyTheme)
createApp(App).use(SwarmUI).mount('#app')
