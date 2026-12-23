import react from '@vitejs/plugin-react'
import path from 'path'
import { defineConfig } from 'vitest/config'

/**
 * shared-business 独立测试配置。
 *
 * 此前这 13 个测试文件是靠 apps/front-react/vitest.config.ts 的 include 跨包借壳运行：
 * 在 front-react 目录下跑测试才会带上它们，单包无法验证，console-react 侧也跑不到。
 * 现在每包自持配置，`pnpm test` 全仓一次覆盖。
 */
export default defineConfig({
  plugins: [react()],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.{test,spec}.{js,mjs,cjs,ts,mts,cts,jsx,tsx}']
  },
  resolve: {
    alias: {
      '@km/shared-utils': path.resolve(__dirname, '../shared-utils/src'),
      '@km/shared-components-react': path.resolve(__dirname, '../shared-components-react/src'),
      '@km/hub-ui-x-react': path.resolve(__dirname, '../hub-ui-x-react/packages')
    }
  }
})
