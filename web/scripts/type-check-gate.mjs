#!/usr/bin/env node
/**
 * 类型检查门禁：只拦截「新增」的 TypeScript 错误，存量错误记录在基线里。
 *
 * 为什么需要它：
 * 仓库积累了约 1400 条存量类型错误，直接 `tsc --noEmit` 必然失败，于是没人跑，
 * 于是「删掉一个还在用的变量」这类错误一路漏到线上（config is not defined）。
 * 门禁让「存量不拦、新增必拦」成为可能：先让检查真跑起来，再逐步清存量。
 *
 * 用法：
 *   node scripts/type-check-gate.mjs           # 检查，有新增错误则 exit 1
 *   node scripts/type-check-gate.mjs --update  # 把当前结果写回基线（仅供确认后手动执行）
 *   node scripts/type-check-gate.mjs --list    # 只打印当前错误，不比对
 */

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const BASELINE_FILE = join(ROOT, 'scripts/type-check-baseline.json')
const TSC = join(ROOT, 'node_modules/typescript/bin/tsc')

/**
 * 每个包的检查入口。tsconfig 必须是「真检查」的那份：
 * 有些包的 tsconfig.json 是空 files 的 references 壳，直接 -p 它会 0 文件假通过。
 */
const TARGETS = [
  { name: '@km/console-react', dir: 'apps/console-react', tsconfig: 'tsconfig.json' },
  { name: '@km/front-react', dir: 'apps/front-react', tsconfig: 'tsconfig.json' },
  { name: '@km/agent-plugin', dir: 'apps/agent-plugin', tsconfig: 'tsconfig.json' },
  { name: '@km/mobile', dir: 'apps/mobile', tsconfig: 'tsconfig.json' },
  { name: '@km/shared-utils', dir: 'packages/shared-utils', tsconfig: 'tsconfig.json' },
  { name: '@km/shared-components-react', dir: 'packages/shared-components-react', tsconfig: 'tsconfig.json' },
  { name: '@km/shared-business', dir: 'packages/shared-business', tsconfig: 'tsconfig.json' },
  { name: '@km/hub-ui-x-react', dir: 'packages/hub-ui-x-react', tsconfig: 'tsconfig.app.json' },
  { name: '@km/vite-plugin-mock', dir: 'packages/vite-plugin-mock', tsconfig: 'tsconfig.json' },
]

const args = new Set(process.argv.slice(2))
const shouldUpdate = args.has('--update')
const listOnly = args.has('--list')

/** 递归收集 tsc 输出里的错误，返回 [{ file, code, message }] */
function parseTscOutput(stdout) {
  const errors = []
  const lines = stdout.split(/\r?\n/)
  // 形如 src/a.tsx(12,5): error TS2304: Cannot find name 'x'.
  const head = /^(.*?)\((\d+),(\d+)\): error (TS\d+): (.*)$/
  for (const line of lines) {
    const m = head.exec(line)
    if (m) {
      // tsc 以 cwd（仓库根）为基准输出相对路径，不再叠加包目录
      const absFile = resolve(ROOT, m[1].trim())
      errors.push({
        file: relative(ROOT, absFile).split(sep).join('/'),
        code: m[4],
        message: m[5].trim(),
      })
      continue
    }
    // 续行（多行错误提示）并入上一条；出现 "Type 'X' is not assignable" 的缩进提示也在此
    if (errors.length > 0 && /^\s{2,}\S/.test(line) && !/^\s*\d+ error/.test(line)) {
      errors[errors.length - 1].message += ' ' + line.trim()
    }
  }
  return errors
}

/** 错误身份不含行号：行号会随无关改动漂移，带上它会产生大量假「新增」 */
function errorKey(e) {
  return `${e.file} :: ${e.code} :: ${e.message}`
}

function runTsc(target) {
  const tsconfig = join(ROOT, target.dir, target.tsconfig)
  if (!existsSync(tsconfig)) return { skipped: true }
  let stdout = ''
  try {
    stdout = execFileSync(process.execPath, [TSC, '--noEmit', '-p', tsconfig], {
      cwd: ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      maxBuffer: 64 * 1024 * 1024,
    })
  } catch (err) {
    // tsc 有错误时 exit 2，输出在 stdout；真正崩溃（配置错）时 stdout 里也带 TS 错误
    stdout = `${err.stdout ?? ''}${err.stderr ?? ''}`
  }
  return { errors: parseTscOutput(stdout) }
}

function collect() {
  const all = []
  for (const target of TARGETS) {
    const { skipped, errors } = runTsc(target)
    if (skipped) {
      console.log(`  - ${target.name}: 跳过（${target.tsconfig} 不存在）`)
      continue
    }
    console.log(`  - ${target.name}: ${errors.length} 条`)
    for (const e of errors) all.push(e)
  }
  return all
}

function toCountMap(errors) {
  const map = new Map()
  for (const e of errors) {
    const key = errorKey(e)
    map.set(key, (map.get(key) ?? 0) + 1)
  }
  return map
}

function loadBaseline() {
  if (!existsSync(BASELINE_FILE)) return new Map()
  const raw = JSON.parse(readFileSync(BASELINE_FILE, 'utf8'))
  return new Map(Object.entries(raw.errors ?? {}))
}

function saveBaseline(errors) {
  const errors_ = Object.fromEntries([...toCountMap(errors)].sort(([a], [b]) => a.localeCompare(b)))
  writeFileSync(
    BASELINE_FILE,
    `${JSON.stringify({ updatedAt: new Date().toISOString(), total: errors.length, errors: errors_ }, null, 2)}\n`,
    'utf8',
  )
  console.log(`基线已写入 ${relative(ROOT, BASELINE_FILE)}，共 ${errors.length} 条。`)
}

console.log('TypeScript 版本:', execFileSync(process.execPath, [TSC, '--version'], { encoding: 'utf8' }).trim())
console.log('开始检查各包类型...')
const current = collect()
console.log(`当前错误合计: ${current.length} 条`)

if (listOnly) process.exit(0)

if (shouldUpdate) {
  saveBaseline(current)
  process.exit(0)
}

const baseline = loadBaseline()
const currentMap = toCountMap(current)

const added = []
for (const [key, count] of currentMap) {
  const was = baseline.get(key) ?? 0
  if (count > was) added.push({ key, delta: count - was })
}

const fixed = []
for (const [key, count] of baseline) {
  if (!currentMap.has(key)) fixed.push({ key, delta: count })
}

if (fixed.length > 0) {
  console.log(`\n有 ${fixed.length} 类存量错误已消失（基线可收紧，确认后运行 --update）`)
}

if (added.length === 0) {
  console.log('\n没有新增类型错误。')
  process.exit(0)
}

console.error(`\n发现 ${added.length} 类新增类型错误（共 ${added.reduce((s, a) => s + a.delta, 0)} 处）：\n`)
for (const { key, delta } of added.sort((a, b) => a.key.localeCompare(b.key))) {
  console.error(`  +${delta}  ${key}`)
}
console.error('\n如确认这些错误是既有问题而非本次改动引入，运行 --update 更新基线。')
process.exit(1)
