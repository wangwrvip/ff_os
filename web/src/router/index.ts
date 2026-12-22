import { createRouter, createWebHistory } from 'vue-router'
import LoginView from '../views/LoginView.vue'
import DesktopView from '../views/DesktopView.vue'
import { useAuthStore } from '../stores/auth'

/** 应用路由：/login 与 /desktop，守卫负责会话与初始化检查。 */
const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/desktop' },
    { path: '/login', component: LoginView, meta: { public: true } },
    { path: '/desktop', component: DesktopView },
    { path: '/:pathMatch(.*)*', redirect: '/desktop' },
  ],
})

// 全局前置守卫：首次访问调用 auth.init() 恢复会话。
router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.initialized) await auth.init()
  if (to.path === '/login') {
    if (auth.user && !auth.needsSetup) return '/desktop'
    return true
  }
  if (!auth.user) return '/login'
  return true
})

export default router
