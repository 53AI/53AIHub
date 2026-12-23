#!/usr/bin/env node
/**
 * Lint 增量门禁：只拦截「新增」的 biome 违规，存量记录在基线里。
 *
 * 为什么需要它：
 * biome.json 已把 noExplicitAny / noConsole / useConsistentTypeDefinitions 设为 error，
 * 全仓存量共 7000+ 条，直接 `pnpm lint` 必红，于是没人跑。
 * 与 type-check-gate.mjs 同一思路：存量不拦、新增必拦。
 *
 * 为什么不用「只跑暂存文件」：
 * 含 any 的文件占全仓 35%，改旧文件里任意一行都会被该文件里的存量 any 卡住提交，
 * 最后只会逼出 `--no-verify`。按「文件+规则+代码内容」计数打基线，改旧文件不受罚，
 * 新增一条才报错。
 *
 * 数据源用 github reporter 而非 json：json 会内嵌整个 sourceCode，全仓 208MB；
 * github reporter 每诊断一行，同样规模 936KB、2 秒跑完。
 *
 * 用法：
 *   node scripts/lint-gate.mjs           # 检查，有新增违规则 exit 1
 *   node scripts/lint-gate.mjs --update  # 把当前结果写回基线（仅供确认后手动执行）
 *   node scripts/lint-gate.mjs --list    # 只打印当前违规，不比对
 */

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const BASELINE_FILE = join(ROOT, 'scripts/lint-baseline.json')
const BIOME = join(ROOT, 'node_modules/@biomejs/biome/bin/biome')

const args = new Set(process.argv.slice(2))
const shouldUpdate = args.has('--update')
const listOnly = args.has('--list')

/** 只统计 error 级别；warn 交给开发时看，不进基线 */
const SEVERITY = 'error'

// ::error title=lint/suspicious/noExplicitAny,file=apps\a.tsx,line=1,endLine=1,col=2,endColumn=9::msg
const DIAGNOSTIC = /^::(error|warning) title=([^,]+),file=([^,]+),line=(\d+),/

/**
 * 违规身份不含行号：行号会随无关改动漂移，带上它会产生大量假「新增」。
 * 用「文件 + 规则」聚合计数：某文件新增一条 any 时计数 +1，能被抓到；
 * 改旧文件的格式/挪行不会改变计数，不会被误拦。
 */
function diagnosticKey(rule, file) {
  return `${file} :: ${rule}`
}

function runBiome() {
  let stdout = ''
  try {
    stdout = execFileSync(process.execPath, [
      BIOME,
      'lint',
      '.',
      `--reporter=github`,
      `--max-diagnostics=0`,
      `--diagnostic-level=${SEVERITY}`,
    ], {
      cwd: ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      maxBuffer: 256 * 1024 * 1024,
    })
  } catch (err) {
    // biome 有 error 时 exit 非 0，诊断在 stdout
    stdout = `${err.stdout ?? ''}${err.stderr ?? ''}`
  }

  const counts = new Map()
  for (const line of stdout.split(/\r?\n/)) {
    const m = DIAGNOSTIC.exec(line)
    if (!m || m[1] !== SEVERITY) continue
    const relFile = m[3].replace(/\\/g, '/')
    const key = diagnosticKey(m[2], relFile)
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return counts
}

function loadBaseline() {
  if (!existsSync(BASELINE_FILE)) return new Map()
  const raw = JSON.parse(readFileSync(BASELINE_FILE, 'utf8'))
  return new Map(Object.entries(raw.violations ?? {}))
}

function saveBaseline(counts) {
  const violations = Object.fromEntries([...counts].sort(([a], [b]) => a.localeCompare(b)))
  const total = [...counts.values()].reduce((s, n) => s + n, 0)
  writeFileSync(
    BASELINE_FILE,
    `${JSON.stringify({ updatedAt: new Date().toISOString(), total, violations }, null, 2)}\n`,
    'utf8',
  )
  console.log(`基线已写入 ${relative(ROOT, BASELINE_FILE)}，共 ${total} 条（${counts.size} 个文件×规则组合）。`)
}

console.log('开始 lint 全仓检查...')
const current = runBiome()
const currentTotal = [...current.values()].reduce((s, n) => s + n, 0)
console.log(`当前 ${SEVERITY} 级违规合计: ${currentTotal} 条`)

if (listOnly) {
  for (const [key, count] of [...current].sort((a, b) => b[1] - a[1]).slice(0, 50)) {
    console.log(`  ${count}  ${key}`)
  }
  process.exit(0)
}

if (shouldUpdate) {
  saveBaseline(current)
  process.exit(0)
}

const baseline = loadBaseline()
if (baseline.size === 0) {
  console.log('\n基线为空，按全量登记一次：运行 `node scripts/lint-gate.mjs --update`。')
  process.exit(1)
}

const added = []
for (const [key, count] of current) {
  const was = baseline.get(key) ?? 0
  if (count > was) added.push({ key, delta: count - was })
}

const improved = []
for (const [key, was] of baseline) {
  const now = current.get(key) ?? 0
  if (now < was) improved.push({ key, delta: was - now })
}

if (improved.length > 0) {
  console.log(`\n有 ${improved.length} 个文件×规则的存量违规已减少（基线可收紧，确认后运行 --update）`)
}

if (added.length === 0) {
  console.log('\n没有新增 lint 违规。')
  process.exit(0)
}

const addedTotal = added.reduce((s, a) => s + a.delta, 0)
console.error(`\n发现 ${added.length} 处新增 lint 违规（共 ${addedTotal} 条）：\n`)
for (const { key, delta } of added.sort((a, b) => a.key.localeCompare(b.key))) {
  console.error(`  +${delta}  ${key}`)
}
console.error('\n查看具体位置：node scripts/lint-gate.mjs --list')
console.error('如确认是既有问题而非本次改动引入，运行 --update 更新基线。')
process.exit(1)
