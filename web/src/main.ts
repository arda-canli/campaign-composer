import { createPinia } from 'pinia'
import { createApp } from 'vue'
import { createWebHistory } from 'vue-router'
import App from './App.vue'
import { wireUnauthorized } from './auth/redirect'
import { createAppRouter } from './router'
import './styles/fonts'
import './styles/system.css'
import './styles/app.css'

const pinia = createPinia()
const router = createAppRouter({ history: createWebHistory(), pinia })
wireUnauthorized(router, pinia)

createApp(App).use(pinia).use(router).mount('#app')
