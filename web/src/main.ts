import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'

// 创建 Vue 应用并挂载 Pinia 与路由。
createApp(App).use(createPinia()).use(router).mount('#app')
