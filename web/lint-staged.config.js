module.exports = {
  // 提交时只做「无争议」的处理：格式化 + 整理 import，不跑 lint 规则。
  // 为什么关 linter：biome.json 已把 noExplicitAny 等设为 error，全仓存量 7000+ 条，
  // lint-staged 只处理暂存文件，改一个旧文件就会被该文件的存量 any 卡住提交。
  // 新增违规的拦截由 pre-commit 里的 scripts/lint-gate.mjs（基线比对）负责。
  '*.{js,jsx,ts,tsx,vue,css,scss,sass,less,styl,json,md,yml,yaml}': [
    'biome check --write --linter-enabled=false --no-errors-on-unmatched'
  ]
}
