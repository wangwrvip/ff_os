import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import LoginView from './LoginView.vue'
import { useAuthStore } from '../stores/auth'

describe('LoginView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('needsSetup=true 时渲染初始化表单并调用 store.setup', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const store = useAuthStore()
    store.needsSetup = true
    const setupSpy = vi.spyOn(store, 'setup').mockResolvedValue(undefined)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/login', component: LoginView },
        { path: '/desktop', component: { template: '<div />' } },
      ],
    })
    await router.push('/login')
    await router.isReady()
    const wrapper = mount(LoginView, { global: { plugins: [pinia, router] } })
    expect(wrapper.find('[data-testid="token"]').exists()).toBe(true)
    await wrapper.find('[data-testid="token"]').setValue('tok')
    await wrapper.find('[data-testid="username"]').setValue('admin')
    await wrapper.find('[data-testid="password"]').setValue('password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(setupSpy).toHaveBeenCalledWith('tok', 'admin', 'password123')
  })
})
