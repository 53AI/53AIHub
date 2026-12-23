import react from '@vitejs/plugin-react'
import path from 'path'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.{test,spec}.{js,mjs,cjs,ts,mts,cts,jsx,tsx}'],
    // 全量并发（118 个文件）时机器负载高，knowledge/wiki 这类渲染 antd 的重组件用例
    // 会超过默认 5s；超时后 cleanup 不执行，残留 DOM 还会让同文件后续用例报
    // "Found multiple elements"。这里统一放宽到 30s。
    testTimeout: 30_000,
    hookTimeout: 30_000,
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json', 'html'],
      include: ['src/components/**/*.{ts,tsx}'],
      exclude: ['src/**/*.d.ts', 'src/**/*.test.{ts,tsx}']
    }
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
      '@km/hub-ui-x-react': path.resolve(__dirname, '../../packages/hub-ui-x-react/packages'),
      '@km/shared-business/chat': path.resolve(
        __dirname,
        '../../packages/shared-business/src/chat/index.ts'
      ),
      '@km/shared-business': path.resolve(__dirname, '../../packages/shared-business/src'),
      '@km/shared-components-react': path.resolve(
        __dirname,
        '../../packages/shared-components-react/src'
      ),
      '@km/shared-utils': path.resolve(__dirname, '../../packages/shared-utils/src')
    }
  }
})
