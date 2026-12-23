import react from '@vitejs/plugin-react'
import path from 'path'
import { defineConfig } from 'vitest/config'

/**
 * hub-ui-x-react 独立测试配置。
 *
 * 此前这 8 个测试文件靠 apps/front-react/vitest.config.ts 的 include 跨包借壳运行，
 * 单包无法验证。现在每包自持配置。
 */
export default defineConfig({
  plugins: [react()],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./test/setup.ts'],
    include: ['packages/**/*.{test,spec}.{js,mjs,cjs,ts,mts,cts,jsx,tsx}']
  },
  resolve: {
    alias: {
      '@km/hub-ui-x-react': path.resolve(__dirname, './packages')
    }
  }
})
