/**
 * Agent Create 模块语言包
 *
 * 在 shared-business 内维护，各端合并使用
 */
import { buildMessages, type KeyRow } from '../../locales'

// ==================== 通用翻译 ====================

const COMMON_KEYS = [
  // 操作
  ['action.add', '添加', '添加', 'Add', '追加'],
  ['action.cancel', '取消', '取消', 'Cancel', 'キャンセル'],
  ['action.close', '关闭', '關閉', 'Close', '閉じる'],
  ['action.confirm', '确认', '確認', 'Confirm', '確認'],
  ['action.edit', '编辑', '編輯', 'Edit', '編集'],
  ['action.open', '打开', '打開', 'Open', '開く'],
  ['action.sort', '排序', '排序', 'Sort', '並び替え'],
  ['action.copy', '复制', '複製', 'Copy', 'コピー'],
  ['action.copy_success', '已复制', '已複製', 'Copied', 'コピーしました'],
  ['action.shrink', '缩小', '縮小', 'Shrink', '縮小'],
  ['action.amplify', '扩大', '擴大', 'Expand', '拡大'],
  ['action.save', '保存', '保存', 'Save', '保存'],
  ['action.operation', '操作', '操作', 'Operation', '操作'],
  ['action.setting', '设置', '設置', 'Settings', '設定'],
  ['action.added', '已添加', '已添加', 'Added', '追加済み'],
  ['action.reset', '重置', '重置', 'Reset', 'リセット'],
  ['action.success', '成功', '成功', 'Success', '成功'],
  ['action.reset_success', '重置成功', '重置成功', 'Reset successful', 'リセット成功'],
  ['action.sync', '同步', '同步', 'Sync', '同期'],
  ['action.sync_success', '已同步', '已同步', 'Sync successful', '同期成功'],
  ['action.upload', '上传', '上傳', 'Upload', 'アップロード'],
  // 创建弹框
  ['dialog.basic_info', '基本信息', '基本信息', 'Basic Info', '基本情報'],
  ['dialog.tab_builtin', '系统内置', '系統內置', 'System Built-in', 'システム内蔵'],
  ['dialog.tab_thirdparty', '三方接入', '三方接入', 'Third-party Access', 'サードパーティ接続'],
  ['dialog.platform_builtin', '平台内置', '平台內置', 'Platform Built-in', 'プラットフォーム内蔵'],
  ['dialog.third_party', '三方接入', '三方接入', 'Third-party Integration', '第三者連携'],
  ['dialog.feature_developing', '功能开发中', '功能開發中', 'Feature in development', '機能開発中'],
  [
    'dialog.error_name_required',
    '请输入应用名称',
    '請輸入應用名稱',
    'Please enter app name',
    'アプリ名を入力してください'
  ],
  [
    'dialog.error_avatar_required',
    '请上传头像',
    '請上傳頭像',
    'Please upload avatar',
    'アバターをアップロードしてください'
  ],
  [
    'dialog.error_platform_required',
    '请选择平台',
    '請選擇平台',
    'Please select platform',
    'プラットフォームを選択してください'
  ],
  ['dialog.error_create_failed', '创建失败', '創建失敗', 'Create failed', '作成失敗'],
  // 表单
  ['form.input_placeholder', '请输入', '請輸入', 'Please input', '入力してください'],
  [
    'form.input_placeholder_max_length',
    '最大输入{max}字',
    '最大輸入{max}字',
    'Max {max} characters',
    '最大{max}文字'
  ],
  ['form.select_placeholder', '请选择', '請選擇', 'Please select', '選択してください'],
  ['form.upload_placeholder', '请上传', '請上傳', 'Please upload', 'アップロードしてください'],
  ['form.set_variable_placeholder', '设置变量', '設置變量', 'Set variable', '変数を設定'],
  ['form.desc', '描述', '描述', 'Description', '説明'],
  // 通用字段
  ['common.description', '描述', '描述', 'Description', '説明'],
  ['common.name', '名称', '名稱', 'Name', '名前'],
  ['common.group', '分组', '分組', 'Group', 'グループ'],
  ['common.input', '输入', '輸入', 'Input', '入力'],
  ['common.output', '输出', '輸出', 'Output', '出力'],
  ['common.type', '类型', '類型', 'Type', 'タイプ'],
  ['common.scene', '场景', '場景', 'Scene', 'シナリオ'],
  ['common.limit', '限制', '限制', 'Limit', '制限'],
  ['common.second', '秒', '秒', 'second(s)', '秒'],
  ['common.send', '发送', '發送', 'send', '送信'],
  ['common.restart', '重新开始', '重新開始', 'Restart', '再起動'],
  // 通用术语
  ['term.access_model', '模型', '模型', 'Model', 'モデル'],
  ['term.agent_type', '智能体类型', '智能體類型', 'Agent Type', 'エージェントタイプ'],
  ['term.agent_type_chat', '对话型', '對話型', 'Chat', 'チャット型'],
  ['term.agent_type_chat_v2', '对话', '對話', 'Chat', 'チャット'],
  ['term.agent_type_completion_v2', '工作流', '工作流', 'Workflow', 'ワークフロー'],
  ['term.select_agent', '智能体', '智能體', 'Agent', 'エージェント選択'],
  ['term.how_get', '如何获取？', '如何獲取？', 'How to get?', '取得方法は？'],
  ['term.api_botid', 'Bot ID', 'Bot ID', 'Bot ID', 'Bot ID'],
  ['term.api_botid_en', 'Bot ID', 'Bot ID', 'Bot ID', 'Bot ID'],
  ['term.api_host', 'API Host', 'API Host', 'API Host', 'APIホスト'],
  ['term.api_secret', 'API Secret', 'API Secret', 'API Secret', 'APIシークレット'],
  ['term.ap_host_fastgpt', 'API 域名', 'API 域名', 'API Domain', 'APIドメイン'],
  ['term.api_appid', 'App ID', 'App ID', 'App ID', 'アプリID'],
  ['term.api_key', 'API Key', 'API Key', 'API Key', 'APIキー'],
  ['term.optimize', '优化', '優化', 'Optimize', '最適化'],
  [
    'term.optimize_tip',
    'AI 优化提示词，让效果更好',
    'AI 優化提示詞，讓效果更好',
    'AI optimizes prompts for better results',
    'AIがプロンプトを最適化し、より良い効果を出します'
  ],
  [
    'term.generate_tip',
    'AI 生成提示词',
    'AI 生成提示詞',
    'AI generates prompt',
    'AIがプロンプトを生成'
  ],
  [
    'term.feature_coming_soon',
    '功能即将上线',
    '功能即將上線',
    'Feature coming soon',
    '機能はまもなく公開'
  ],
  [
    'term.agent_not_found',
    '未找到智能体',
    '未找到智能體',
    'Agent not found',
    'エージェントが見つかりません'
  ],
  ['term.output_variable', '输出变量', '輸出變量', 'Output Variable', '出力変数'],
  ['term.pictorial_image', '示图', '示圖', 'Diagram', '示図'],
  ['term.start_running', '开始运行', '開始運行', 'Start Running', '実行開始'],
  [
    'term.sync_output_variable',
    '同步输出变量',
    '同步輸出變量',
    'Sync Output Variable',
    '出力変数を同期'
  ],
  // 单位
  ['unit.messages', '条消息', '條消息', 'message(s)', '件メッセージ'],
  ['unit.messages_v2', '条/对话', '條/對話', 'message(s)/dialogue', '件/対話'],
  // 对话限制
  [
    'limit.over_message',
    '超出限制提示语',
    '超出限制提示語',
    'Over limit message',
    '制限超過メッセージ'
  ],
  ['limit.every_dialogue', '每轮对话限制', '每輪對話限制', 'Limit per dialogue', '対話ごとの制限'],
  [
    'limit.dialogue_frequency',
    '对话频率限制',
    '對話頻率限制',
    'Dialogue frequency limit',
    '対話頻度制限'
  ],
  [
    'limit.dialogue_total',
    '对话总条数限制',
    '對話總條數限制',
    'Dialogue total limit',
    '対話総数制限'
  ],
  [
    'agent.name_palceholder',
    '请输入智能体名称',
    '请输入智能体名称',
    'Please enter agent name',
    'エージェント名を入力してください'
  ],
  [
    'agent.desc_palceholder',
    '请输入智能体描述',
    '请输入智能体描述',
    'Please enter agent description',
    'エージェントの説明を入力してください'
  ],
  // 应用配置
  ['app.debug_preview', '预览与调试', '預覽与調試', 'Debug Preview', 'デバッグプレビュー'],
  ['app.config', '对话增强', '對話增強', 'Dialogue Enhancement', '対話強化'],
  [
    'app.connected_platform',
    '已连接平台',
    '已連接平台',
    'Connected Platform',
    '接続済みプラットフォーム'
  ],
  ['app.usage_case', '使用案例', '使用案例', 'Usage Case', '使用例'],
  ['app.usage_guide', '使用指南', '使用指南', 'Usage Guide', '使用ガイド'],
  ['app.usage_scene', '使用场景', '使用場景', 'Usage Scene', '使用シーン'],
  ['app.file_parse', '文件解析', '文件解析', 'File Parsing', 'ファイル解析'],
  ['app.image_parse', '图片解析', '圖片解析', 'Image Parsing', '画像解析'],
  ['app.opening_statement', '开场白', '開場白', 'Opening Statement', 'オープニング'],
  ['app.opening_welcome', '主动欢迎语', '主動歡迎語', 'Opening Welcome', 'ウェルカムメッセージ'],
  ['app.suggested_questions', '提问引导', '提問引導', 'Suggested Questions', 'おすすめの質問'],
  [
    'app.max_add_tip',
    '最多添加 {max} 个',
    '最多添加 {max} 個',
    'Maximum {max} items',
    '最大 {max} 個まで追加可能'
  ],
  ['app.role_instruction', '角色指令', '角色指令', 'Role Instruction', 'ロール指示'],
  [
    'app.role_instruction_desc',
    '*用于对 AI 的回复做出一系列指令和约束',
    '*用于对 AI 的回复做出一系列指令和约束',
    '*Used to give a series of instructions and constraints on AI responses',
    '*AIの返信に一連の指示と制約を与えるために使用されます'
  ],
  [
    'app.config_change_confirm',
    '修改设置将重置调试区域，需要保存并重新开始调试',
    '修改設置將重置調試區域，需要保存並重新開始調試',
    'Modifying the settings will reset the debug area. You need to save and restart debugging',
    '設定を変更するとデバッグ領域がリセットされます。保存して再開する必要があります'
  ],
  ['app.save_and_restart', '保存并重新开始', '保存並重新開始', 'Save and Restart', '保存して再開'],
  [
    'app.failed_tip',
    '智能体不可用，请检查智能体的接入是否正常，余额是否充足。',
    '智慧體不可用，請檢查智慧體的接入是否正常，餘額是否充足。',
    'The agent is unavailable. Please check if the agent connection is normal and if the balance is sufficient.',
    'エージェントは利用不可です。エージェントの接続状況が正常か、残高が充足しているかを確認してください。'
  ],
  // 成员权限
  ['user.register_user', '注册用户', '註冊用戶', 'Registered Users', '登録ユーザー'],
  ['user.internal_user', '内部用户', '內部用戶', 'Internal Users', '内部ユーザー'],
  ['user.use_scope', '成员与权限', '成員與權限', 'Use Scope', '使用範囲'],
  ['usage_range', '使用范围', '使用範圍', 'Usage Range', '使用範囲'],
  // 错误提示
  ['error.unknown', '未知错误', '未知錯誤', 'Unknown error', '不明なエラー'],
  [
    'error.not_found_url',
    '未找到有效的 URL',
    '未找到有效的 URL',
    'No valid URL found',
    '有効なURLが見つかりません'
  ],
  // 对话相关
  ['chat.empty_desc', '暂无对话记录', '暫無對話記錄', 'No chat history', '対話履歴なし'],
  ['chat.input', '输入', '輸入', 'Input', '入力'],
  ['chat.output', '输出', '輸出', 'Output', '出力']
] as const

// ==================== 模块描述 ====================

const MODULE_KEYS = [
  [
    'module.agent_sort_desc',
    '数字越大排名越靠前',
    '數字越大排名越靠前',
    'Higher number means higher rank',
    '数字が大きいほど上位に表示'
  ],
  ['module.website_info_name', '站点名称', '站点名称', 'Site Name', 'サイト名'],
  ['module.platform_model_base_url', 'API Base', 'API Base', 'API Base', 'API Base'],
  ['module.platform_model_base_url_maxkb', 'API 域名', 'API 域名', 'API Domain', 'APIドメイン'],
  ['module.platform_model_webhook_url', 'Webhook URL', 'Webhook URL', 'Webhook URL', 'Webhook URL'],
  [
    'module.ai_toolbox_search_placeholder',
    '搜索智能体',
    '搜索智能體',
    'Search agents',
    'エージェント検索'
  ],
  ['module.model_setting', '模型设置', '模型設置', 'Model Settings', 'モデル設定'],
  ['module.recall_count', '召回数量', '召回數量', 'Recall Count', 'リコール数'],
  [
    'module.recall_count_desc',
    '用于筛选与用户问题相似度最高的文本片段。系统同时会根据选用模型上下文窗口大小动态调整分段数量。',
    '用於篩選與用戶問題相似度最高的文本片段。系統同時會根據選用模型上下文窗口大小動態調整分段數量。',
    'Used to filter text fragments with highest similarity to user question. System dynamically adjusts segment count based on model context window size.',
    'ユーザーの問題に最も高い類似度を持つテキストスライスを選択。システムはモデルのコンテキストウィンドウサイズに応じてセグメント数を動的に調整。'
  ],
  ['module.question_rewrite', '问题改写', '問題改寫', 'Question Rewrite', '質問書き換え'],
  [
    'module.reranking_desc',
    '重排序模型将根据候选文档列表与用户问题语义匹配度进行重新排序，从而改进语义排序的结果',
    '重排序模型將根據候選文檔列表與用戶問題語義匹配度進行重新排序，從而改進語義排序的結果',
    'Reranking model reranks candidate documents based on semantic matching with user question, improving semantic sorting results',
    '再順序付けモデルは候補文書とユーザー問題の語義マッチング度に基づいて再順序付けを行い、語義順序の結果を改善'
  ],
  ['module.web_search', '联网搜索', '聯網搜索', 'Web Search', 'Web検索'],
  [
    'module.web_search_model_unsupported',
    '当前模型不支持模型联网搜索，已自动调整联网搜索设置',
    '當前模型不支持模型聯網搜索，已自動調整聯網搜索設置',
    'The selected model does not support native web search. Web search settings were adjusted.',
    '選択したモデルはモデル内蔵のウェブ検索に対応していません。ウェブ検索設定を調整しました。'
  ],
  ['module.knowledge_scope', '知识范围', '知識範圍', 'Knowledge Scope', 'ナレッジ範囲'],
  [
    'module.knowledge_scope_desc',
    '选择知识库范围',
    '選擇知識庫範圍',
    'Select knowledge base scope',
    'ナレッジベース範囲を選択'
  ],
  ['module.dynamic_knowledge', 'Wiki', 'Wiki', 'Wiki', 'Wiki'],
  [
    'setting.all_knowledge_base',
    '全部知识库',
    '全部知識庫',
    'All Knowledge Bases',
    'すべてのナレッジベース'
  ],
  ['module.knowledge_graph', '知识图谱', '知識圖譜', 'Knowledge Graph', 'ナレッジグラフ'],
  // 模型名称
  ['model.fast_reasoning', '快速推理', '快速推理', 'Fast Reasoning', '高速推論'],
  ['model.rerank', '重排序', '重排序', 'Rerank', '再ランキング'],
  // Knowledge 生成配置
  ['module.generation_config', '生成配置', '生成配置', 'Generation Config', '生成設定'],
  ['module.score_threshold', '分数阈值', '分數閾值', 'Score Threshold', 'スコア閾値'],
  ['module.answer_preference', '回答偏好', '回答偏好', 'Answer Preference', '回答嗜好'],
  [
    'module.answer_preference_placeholder',
    '请输入回答偏好内容',
    '請輸入回答偏好內容',
    'Enter answer preference',
    '回答嗜好を入力してください'
  ],
  ['module.out_of_range_reply', '拒答策略', '拒答策略', 'Out-of-range Reply', '拒否戦略'],
  [
    'module.out_of_range_reply_desc',
    '超出知识库范围时的回复',
    '超出知識庫範圍時的回覆',
    'Reply when out of knowledge base',
    'ナレッジベース範囲外の時の返信'
  ],
  [
    'module.out_of_range_reply_placeholder',
    '请输入拒答时的回复内容',
    '請輸入拒答時的回覆內容',
    'Enter reply content',
    '拒否時の返信内容を入力してください'
  ],
  [
    'module.out_of_range_reply_prompt_placeholder',
    '请输入拒答时的提示词',
    '請輸入拒答時的提示詞',
    'Enter rejection prompt',
    '拒否時のプロンプトを入力してください'
  ],
  ['module.reject_strategy', '拒答策略', '拒答策略', 'Reject Strategy', '拒否戦略'],
  [
    'module.reject_strategy_desc',
    '超出知识库范围时的回复策略',
    '超出知識庫範圍時的回覆策略',
    'Reply strategy when question is out of knowledge base scope',
    'ナレッジベース範囲外の質問に対する返信戦略'
  ],
  ['module.reject_strategy_fixed_reply', '固定回复', '固定回覆', 'Fixed Reply', '固定返信'],
  ['module.reject_strategy_continue', '继续对话', '繼續對話', 'Continue', '続行'],
  ['module.default_enable', '默认启用', '默認啟用', 'Default Enable', 'デフォルト有効'],
  ['module.max_result', '最大结果', '最大結果', 'Max Result', '最大結果'],
  [
    'module.web_search_desc',
    '启用后将进行联网搜索获取实时信息',
    '啟用後將進行聯網搜索獲取實時信息',
    'Enable web search for real-time information',
    'Web検索を有効にしてリアルタイム情報を取得'
  ],
  ['setting1.enabled', '已启用', '已啟用', 'Enabled', '有効'],
  ['setting1.disabled', '未启用', '未啟用', 'Disabled', '無効'],
  // Workbench 模块
  [
    'work_ai.planning_reasoning_model',
    '规划推理模型',
    '規劃推理模型',
    'Planning & Reasoning Model',
    '計画・推論モデル'
  ],
  [
    'work_ai.skill_execution_model',
    '技能执行模型',
    '技能執行模型',
    'Skill Execution Model',
    'スキル実行モデル'
  ],
  ['work_ai.skill_config', '技能配置', '技能配置', 'Skill Configuration', 'スキル設定'],
  [
    'work_ai.planning_reasoning_model_tip',
    '负责任务拆解、路径规划和复杂逻辑推理',
    '負責任務拆解、路徑規劃和複雜邏輯推理',
    'Responsible for task decomposition, path planning and complex reasoning',
    'タスク分解、パス計画、複雑な推論を担当'
  ],
  [
    'work_ai.skill_execution_model_tip',
    '负责生成代码、调用 API和处理具体任务',
    '負責生成代碼、調用 API和處理具體任務',
    'Responsible for code generation, API calls and specific tasks',
    'コード生成、API呼び出し、具体的なタスクを担当'
  ],
  ['work_ai.model_setting', '模型设置', '模型設置', 'Model Settings', 'モデル設定'],
  ['work_ai.meta_instruction', '元指令', '元指令', 'Meta Instruction', 'メタ指示'],
  // Knowledge 模块提示文字
  [
    'knowledge.fast_reasoning_tip',
    '快速输出答案，高效信息获取',
    '快速輸出答案，高效信息獲取',
    'Quick output for efficient information retrieval',
    '高速出力で効率的な情報取得'
  ],
  [
    'knowledge.deep_thinking_tip',
    '先思考后回答，复杂问题破解',
    '先思考後回答，複雜問題破解',
    'Think before answering for complex problems',
    '複雑な問題に対して思考してから回答'
  ],
  [
    'knowledge.question_rewrite_tip',
    '开启后，在多轮对话中，会根据上下文内容对问题进行改写，提升对话连续性',
    '開啟後，在多輪對話中，會根據上下文內容對問題進行改寫，提升對話連續性',
    'Enable to rewrite questions based on context for better dialogue continuity',
    '有効にすると、マルチターン対話でコンテキストに基づいて質問を書き換え'
  ],
  [
    'knowledge.answer_preference_tip',
    '开启后，支持自定义回答输出的要求',
    '開啟後，支持自定義回答輸出的要求',
    'Enable to customize answer output requirements',
    '有効にすると回答出力の要件をカスタマイズ可能'
  ],
  [
    'knowledge.wiki_search_tip',
    '启用后将进行 Wiki 检索',
    '啟用後將進行 Wiki 檢索',
    'Enable to search Wiki for relevant information',
    '有効にするとWikiから関連情報を検索'
  ],
  [
    'knowledge.graph_search_tip',
    '启用后将从知识图谱查找相关知识',
    '啟用後將從知識圖譜查找相關知識',
    'Enable to search knowledge graph for relevant information',
    '有効にするとナレッジグラフから関連情報を検索'
  ],
  ['knowledge.bocha_api', '博查（API）', '博查（API）', 'Bocha (API)', '博查（API）']
] as const

// ==================== 平台短名称 ====================

const PLATFORM_SHORT_KEYS = [
  ['platform.bailian', '阿里百炼', '阿里百炼', 'Bailian', '阿里百炼'],
  ['platform.n8n', 'N8N', 'N8N', 'N8N', 'N8N'],
  ['platform.dify', 'Dify', 'Dify', 'Dify', 'Dify'],
  ['platform.dify_agent', 'Dify', 'Dify', 'Dify', 'Dify'],
  ['platform.volcengine', '火山引擎', '火山引擎', 'Volcengine', '火山エンジン'],
  ['platform.yuanqi', '腾讯元器', '腾讯元器', 'Yuanqi', '元器'],
  ['platform.53ai', '53AI', '53AI', '53AI', '53AI'],
  ['platform.fastgpt', 'FastGPT', 'FastGPT', 'FastGPT', 'FastGPT'],
  ['platform.coze', 'Coze', 'Coze', 'Coze', 'Coze']
] as const

// ==================== Agent 嵌套 key ====================

const NESTED_KEYS = [
  [
    'agent.platform_config_loaded',
    '平台配置已加载',
    '平台配置已加載',
    'Platform configuration loaded',
    'プラットフォーム設定が読み込まれました'
  ],
  ['agent.create_title', '创建智能体', '創建智能體', 'Create Agent', 'エージェント作成'],
  ['agent_create_title', '创建智能体', '創建智能體', 'Create Agent', 'エージェント作成'],
  ['agent.no_desc', '暂无描述', '暫無描述', 'No description', '説明なし'],
  // Coze
  ['agent.coze.agent_type_chat', '对话', '對話', 'Chat', 'チャット'],
  [
    'agent.coze.agent_type_chat_desc',
    'AI 可以自主规划并执行任务，与你进行多轮对话',
    'AI 可以自主規劃並執行任務，與你進行多輪對話',
    'AI can autonomously plan and execute tasks, engaging in multi-turn conversations',
    'AIが自律的にタスクを計画・実行し、マルチターンの対話を行います'
  ],
  ['agent.coze.agent_type_workflow', '工作流', '工作流', 'Workflow', 'ワークフロー'],
  [
    'agent.coze.agent_type_workflow_desc',
    '执行固定流程的任务，按照预定义的步骤完成',
    '執行固定流程的任務，按照預定義的步驟完成',
    'Execute fixed process tasks following predefined steps',
    '事前定義された手順に従って、固定プロセスタスクを実行します'
  ],
  ['agent.coze.workflow_link', '工作流链接', '工作流鏈接', 'Workflow Link', 'ワークフローリンク'],
  ['agent.coze.workspace', '工作空间', '工作空間', 'Workspace', 'ワークスペース'],
  ['agent.coze.agent_link', '智能体链接', '智能體鏈接', 'Agent Link', 'エージェントリンク'],
  ['agent.name', 'Bot 名称', 'Bot 名稱', 'Bot Name', 'Bot名'],
  ['agent.input_variable', '输入变量', '輸入變量', 'Input Variable', '入力変数'],
  ['agent.output_variable', '输出变量', '輸出變量', 'Output Variable', '出力変数'],
  // 53AI
  ['agent.53ai.agent_type_chat', '对话', '對話', 'Chat', 'チャット'],
  [
    'agent.53ai.agent_type_chat_desc',
    'AI 可以自主规划并执行任务，与你进行多轮对话',
    'AI 可以自主規劃並執行任務，與你進行多輪對話',
    'AI can autonomously plan and execute tasks, engaging in multi-turn conversations',
    'AIが自律的にタスクを計画・実行し、マルチターンの対話を行います'
  ],
  ['agent.53ai.agent_type_workflow', '工作流', '工作流', 'Workflow', 'ワークフロー'],
  [
    'agent.53ai.agent_type_workflow_desc',
    '执行固定流程的任务，按照预定义的步骤完成',
    '執行固定流程的任務，按照預定義的步驟完成',
    'Execute fixed process tasks following predefined steps',
    '事前定義された手順に従って、固定プロセスタスクを実行します'
  ],
  // Dify
  ['agent.dify.agent_type_chat', '对话', '對話', 'Chat', 'チャット'],
  [
    'agent.dify.agent_type_chat_desc',
    'AI 可以自主规划并执行任务，与你进行多轮对话',
    'AI 可以自主規劃並執行任務，與你進行多輪對話',
    'AI can autonomously plan and execute tasks, engaging in multi-turn conversations',
    'AIが自律的にタスクを計画・実行し、マルチターンの対話を行います'
  ],
  ['agent.dify.agent_type_workflow', '工作流', '工作流', 'Workflow', 'ワークフロー'],
  [
    'agent.dify.agent_type_workflow_desc',
    '执行固定流程的任务，按照预定义的步骤完成',
    '執行固定流程的任務，按照預定義的步驟完成',
    'Execute fixed process tasks following predefined steps',
    '事前定義された手順に従って、固定プロセスタスクを実行します'
  ],
  // FastGPT
  ['agent.fastgpt.agent_type_chat', '对话型', '對話型', 'Chat', 'チャット型'],
  [
    'agent.fastgpt.agent_type_chat_desc',
    '对话型智能体',
    '對話型智能體',
    'Chat agent',
    'チャット型エージェント'
  ],
  ['agent.fastgpt.agent_type_workflow', '工作流型', '工作流型', 'Workflow', 'ワークフロー型'],
  [
    'agent.fastgpt.agent_type_workflow_desc',
    '工作流型智能体',
    '工作流型智能體',
    'Workflow agent',
    'ワークフロー型エージェント'
  ],
  // 关联智能体
  ['agent.relate_app.title', '关联智能体', '關聯智能體', 'Related Agents', '関連エージェント'],
  [
    'agent.relate_app.desc',
    '关联后可在对话中调用其他智能体',
    '關聯後可在對話中調用其他智能體',
    'Related agents can be called during conversations',
    '関連付け後、対話中に他のエージェントを呼び出せます'
  ],
  ['agent.relate_app.input_mapping', '输入映射', '輸入映射', 'Input Mapping', '入力マッピング'],
  // Openclaw
  ['agent.bot_id', 'Bot ID', 'Bot ID', 'Bot ID', 'Bot ID'],
  [
    'agent.bot_id_tooltip',
    '智能体的唯一标识',
    '智能體的唯一標識',
    'Unique identifier for the agent',
    'エージェントの一意識別子'
  ],
  ['agent.secret', 'Secret', 'Secret', 'Secret', 'Secret'],
  [
    'agent.secret_tooltip',
    '用于 API 调用鉴权的密钥',
    '用於 API 調用鑒權的密鑰',
    'Secret key for API authentication',
    'API認証用のシークレットキー'
  ],
  ['agent.ws_url', 'WS Url', 'WS Url', 'WS Url', 'WS Url'],
  [
    'agent.ws_url_tooltip',
    'WebSocket 连接地址',
    'WebSocket 連接地址',
    'WebSocket connection URL',
    'WebSocket接続URL'
  ],
  [
    'agent.step1_install_plugin',
    '1. 安装插件：复制以下指令到命令行执行',
    '1. 安裝插件：複製以下指令到命令行執行',
    '1. Install plugin: Copy the following command and run it in the command line',
    '1. プラグインをインストール：以下のコマンドをコマンドラインで実行'
  ],
  [
    'agent.step2_config_secret',
    '2. 配置密钥：复制以下配置信息供插件连接使用',
    '2. 配置密鑰：複製以下配置信息供插件連接使用',
    '2. Configure secret: Copy the configuration below for the plugin connection',
    '2. シークレットを設定：以下の設定情報をプラグイン接続に使用します'
  ],
  [
    'agent.step3_restart_service',
    '2. 重启本地 OpenClaw 服务',
    '2. 重啟本地 OpenClaw 服務',
    '2. Restart local OpenClaw service',
    '2. ローカル OpenClaw サービスを再起動'
  ],
  ['agent.access_config', '访问配置', '訪問配置', 'Access Config', 'アクセス設定'],
  ['agent.access_process', '接入流程', '接入流程', 'Access Process', '接続プロセス'],
  ['agent.usage_guide_title', '使用说明', '使用說明', 'Usage Guide', '使用ガイド'],
  ['agent.app_config', '应用配置', '應用配置', 'App Config', 'アプリ設定'],
  ['agent.save_success', '保存成功', '保存成功', 'Saved successfully', '保存成功'],
  ['agent.publish', '发布', '發布', 'Publish', '公開'],
  ['agent.recently_saved', '最近保存', '最近保存', 'Recently saved', '最近保存'],
  ['agent.logo', 'Logo', 'Logo', 'Logo', 'ロゴ'],
  ['agent.edit_info', '编辑信息', '編輯信息', 'Edit Info', '情報編集'],
  ['agent.qrcode', '二维码', '二維碼', 'QR Code', 'QRコード'],
  ['agent.channel_name', '渠道名称', '渠道名稱', 'Channel Name', 'チャンネル名'],
  [
    'agent.please_fill_channel_name',
    '请填写渠道名称',
    '請填寫渠道名稱',
    'Please enter channel name',
    'チャンネル名を入力してください'
  ],
  [
    'agent.please_fill_usage_guide',
    '请填写使用说明',
    '請填寫使用說明',
    'Please enter usage guide',
    '使用ガイドを入力してください'
  ],
  ['agent.edit_channel', '编辑渠道', '編輯渠道', 'Edit Channel', 'チャンネル編集'],
  ['agent.add_channel', '添加渠道', '添加渠道', 'Add Channel', 'チャンネル追加'],
  ['agent.usage_channel', '使用渠道', '使用渠道', 'Usage Channel', '使用チャンネル'],
  ['agent.usage_scene', '使用场景', '使用場景', 'Usage Scene', '使用シーン'],
  ['agent.usage_case', '使用案例', '使用案例', 'Usage Case', '使用例'],
  [
    'agent.scene_limit_reached',
    '使用场景最多支持添加 3 个',
    '使用場景最多支援添加 3 個',
    'Usage scenes are limited to 3',
    '使用シーンは最大3つまで追加可能です'
  ],
  ['agent.no_title', '暂无标题', '暫無標題', 'No title', 'タイトルなし'],
  ['agent.preview_debug', '预览与调试', '預覽與調試', 'Preview & Debug', 'プレビューとデバッグ'],
  [
    'agent.preview_publish_first',
    '请先发布后再进行预览与调试',
    '請先發布後再進行預覽與調試',
    'Please publish first before preview and debugging',
    '先に公開してからプレビューとデバッグを行ってください'
  ],
  [
    'agent.ai_generated_tip',
    '内容由AI生成，无法确保真实准确，仅供参考',
    '內容由AI生成，無法確保真實準確，僅供參考',
    'Content generated by AI, accuracy not guaranteed, for reference only',
    'コンテンツはAIによって生成されており、正確性を保証することはできません。参考用です。'
  ],
  ['agent.relate_app.execution_rule', '执行规则', '執行規則', 'Execution Rule', '実行ルール'],
  ['agent.relate_app.auto_execution', '自动执行', '自動執行', 'Auto Execution', '自動実行'],
  ['agent.relate_app.manual_execution', '手动执行', '手動執行', 'Manual Execution', '手動実行'],
  // 变量
  ['agent.variable_name', '变量名', '變量名', 'Variable Name', '変数名'],
  ['agent.variable_label', '变量标签', '變量標籤', 'Variable Label', '変数ラベル'],
  ['agent.variable_type', '变量类型', '變量類型', 'Variable Type', '変数タイプ'],
  ['agent.variable_desc', '变量描述', '變量描述', 'Variable Description', '変数説明'],
  ['agent.variable_required', '是否必填', '是否必填', 'Required', '必須'],
  ['agent.variable_max_length', '最大长度', '最大長度', 'Max Length', '最大長'],
  [
    'agent.variable_show_word_limit',
    '显示字数限制',
    '顯示字數限制',
    'Show Word Limit',
    '文字数制限表示'
  ],
  ['agent.variable_options', '选项', '選項', 'Options', 'オプション'],
  ['agent.variable_mode', '模式', '模式', 'Mode', 'モード'],
  ['agent.variable_single', '单选', '單選', 'Single', '単一選択'],
  ['agent.variable_multiple', '多选', '多選', 'Multiple', '複数選択'],
  ['agent.file_type', '上传文件类型', '上傳文件類型', 'Upload File Type', 'ファイルタイプ'],
  ['agent.file_type_all', '不限格式', '不限格式', 'All Formats', '全フォーマット'],
  ['agent.file_type_custom', '自定义', '自定義', 'Custom', 'カスタム'],
  ['agent.file_format', '支持文件格式', '支持文件格式', 'Supported Formats', '対応フォーマット'],
  [
    'agent.file_size_limit',
    '单个文件上限',
    '單個文件上限',
    'Single File Limit',
    'ファイルサイズ上限'
  ],
  [
    'agent.file_count_limit',
    '上传最大数量',
    '上傳最大數量',
    'Max Upload Count',
    '最大アップロード数'
  ],
  ['agent.file_count_unit', '个', '個', 'item(s)', '個'],
  ['agent.click_upload', '点击上传', '點擊上傳', 'Click to upload', 'クリックでアップロード'],
  ['agent.view', '查看', '查看', 'View', '表示'],
  ['agent.delete', '删除', '刪除', 'Delete', '削除'],
  [
    'agent.file_size_tip',
    '单个文件大小不超过{size}MB',
    '單個文件大小不超過{size}MB',
    'Single file max {size}MB',
    'ファイルサイズ最大{size}MB'
  ],
  [
    'agent.support_format',
    '支持格式：{formats}',
    '支持格式：{formats}',
    'Supported formats: {formats}',
    '対応フォーマット：{formats}'
  ],
  [
    'agent.preview_not_configured',
    '预览组件未配置',
    '預覽組件未配置',
    'Preview component not configured',
    'プレビューコンポーネント未設定'
  ],
  [
    'agent.error_balance_insufficient',
    'Error: 当前应用模型余额不足',
    'Error: 当前应用模型余额不足',
    'Error: Insufficient model balance',
    'エラー: モデル残高不足'
  ],
  // 基本信息表单
  [
    'agent.name_placeholder',
    '请输入你的应用名称',
    '請輸入你的應用名稱',
    'Enter your app name',
    'アプリ名を入力してください'
  ],
  [
    'agent.desc_placeholder',
    '请描述你的应用，该描述将在应用发布后固定展示',
    '請描述你的應用，該描述將在應用發布後固定展示',
    'Describe your app, shown after publishing',
    'アプリの説明を入力してください（公開後に表示されます）'
  ],
  ['agent.change_avatar', '更换头像', '更換頭像', 'Change Avatar', 'アバター変更'],
  ['agent.ai_search', 'AI 搜索', 'AI 搜索', 'AI Search', 'AI検索'],
  ['agent.date_year', '年', '年', 'Year', '年'],
  ['agent.date_year_month', '年/月', '年/月', 'Year/Month', '年/月'],
  ['agent.date_year_month_day', '年/月/日', '年/月/日', 'Year/Month/Day', '年/月/日'],
  ['agent.date_hour_minute', '时/分', '時/分', 'Hour/Minute', '時/分'],
  ['agent.date_range', '时间范围', '時間範圍', 'Date Range', '日付範囲'],
  [
    'agent.file_parse_tip',
    '支持用户与智能体对话时上传文档（单文件最大 20MB，单次最多 5 个，临时附件默认保留 7 天后自动清理）',
    '支持用戶與智能體對話時上傳文檔（單文件最大 20MB，單次最多 5 個，臨時附件預設保留 7 天後自動清理）',
    'Allow users to upload documents during conversations (max 20MB per file, up to 5 files, auto-cleaned after 7 days)',
    'ユーザーが会話中にドキュメントをアップロード可能（1ファイル最大20MB、最大5件、7日後に自動削除）'
  ],
  [
    'agent.image_parse_tip',
    '支持用户与智能体对话时上传图片',
    '支持用戶與智能體對話時上傳圖片',
    'Allow users to upload images during conversations',
    'ユーザーが会話中に画像をアップロード可能'
  ],
  [
    'agent.guide_scene_tip',
    '补充使用场景说明，引导用户更好地使用智能体',
    '補充使用場景說明，引導用戶更好地使用智能體',
    'Add usage scenarios to help users use the agent better',
    '使用シーンの説明を追加し、ユーザーの利用を支援'
  ],
  [
    'agent.guide_case_tip',
    '补充使用案例说明，帮助用户快速上手智能体',
    '補充使用案例說明，幫助用戶快速上手智能體',
    'Add usage examples to help users get started quickly',
    '使用例を追加し、ユーザーの利用開始を支援'
  ],
  [
    'agent.guide_channel_tip',
    '添加使用渠道，方便用户在不同平台使用智能体',
    '添加使用渠道，方便用戶在不同平台使用智能體',
    'Add channels to help users access the agent on different platforms',
    'チャンネルを追加し、ユーザーが異なるプラットフォームでエージェントにアクセス可能に'
  ],
  [
    'agent.relate_tip',
    '将智能体的"输出"赋值给关联场景智能体的"输入"，实现多场景任务的自动化流转。',
    '將智能體的"輸出"賦值給關聯場景智能體的"輸入"，實現多場景任務的自動化流轉。',
    'Map agent output to related agent input for automated multi-scene workflows',
    'エージェントの出力を関連エージェントの入力にマッピングし、マルチシーンタスクの自動化を実現'
  ],
  [
    'agent.relate_knowledge.title',
    '关联知识库',
    '關聯知識庫',
    'Linked Knowledge Bases',
    '関連ナレッジベース'
  ],
  [
    'agent.relate_knowledge.tip',
    '选择空间或知识库后，该智能体可面向所有可用成员公开检索所选知识，不受原知识库权限限制。',
    '選擇空間或知識庫後，該智能體可面向所有可用成員公開檢索所選知識，不受原知識庫權限限制。',
    'Selected spaces or knowledge bases will be publicly searchable by all users of this agent, regardless of original library permissions.',
    '選択したスペースまたはナレッジベースは、元の権限に関わらず本エージェントの利用者に公開検索されます。'
  ],
  [
    'agent.relate_knowledge.modal_title',
    '选择关联空间或知识库',
    '選擇關聯空間或知識庫',
    'Select Spaces or Knowledge Bases',
    'スペースまたはナレッジベースを選択'
  ],
  [
    'agent.relate_knowledge.search_placeholder',
    '搜索空间、知识库',
    '搜尋空間、知識庫',
    'Search spaces or libraries',
    'スペースまたはナレッジベースを検索'
  ],
  ['agent.relate_knowledge.space_tag', '空间', '空間', 'Space', 'スペース'],
  ['agent.relate_knowledge.library_tag', '知识库', '知識庫', 'Knowledge Base', 'ナレッジベース'],
  ['agent.relate_knowledge.space_label', '空间', '空間', 'Space', 'スペース'],
  ['agent.relate_knowledge.library_label', '知识库', '知識庫', 'Knowledge Base', 'ナレッジベース'],
  [
    'agent.relate_knowledge.included_by_space',
    '已随空间纳入',
    '已隨空間納入',
    'Included with space',
    'スペースに含まれます'
  ],
  [
    'agent.relate_knowledge.empty',
    '暂无可关联的空间或知识库',
    '暫無可關聯的空間或知識庫',
    'No available spaces or knowledge bases',
    '関連付け可能なスペースやナレッジベースがありません'
  ],
  [
    'agent.relate_knowledge.selected_count',
    '已选 {spaceCount} 个空间、{libraryCount} 个知识库',
    '已選 {spaceCount} 個空間、{libraryCount} 個知識庫',
    'Selected {spaceCount} spaces, {libraryCount} knowledge bases',
    '{spaceCount} 件のスペース、{libraryCount} 件のナレッジベースを選択中'
  ],
  [
    'agent.relate_knowledge.selected_simple_count',
    '已选 {count} 个',
    '已選 {count} 個',
    '{count} selected',
    '{count}件選択済み'
  ],
  ['agent.config_title', '应用配置', '應用配置', 'App Configuration', 'アプリ設定'],
  ['agent.chat_enhance', '对话增强', '對話增強', 'Chat Enhancement', '対話強化'],
  ['agent.usage_help', '使用帮助', '使用幫助', 'Usage Help', '使用ガイド'],
  ['agent.frontend_sort', '前台排序', '前台排序', 'Frontend Sort', 'フロントエンド表示順'],
  ['agent.model_settings', '模型设置', '模型設置', 'Model Settings', 'モデル設定'],
  [
    'agent.role_instruction_placeholder',
    '#角色设定\n（例如：资深职场顾问，风格专业严谨）\n\n#技能要求\n1. （例如：分析职场问题并给出解决方案）\n\n#输出示例\n用户输入：（例如：新入职团队，怎么快速融入并建立好人际关系？）输出：（例如：建议你可以从这几点入手：1. 主动和同事做简短自我介绍，重点说明自己的岗位和能提供的支持；2. 先快速熟悉团队的工作节奏和沟通习惯，不急于发表观点。）\n\n#限制\n（例如：不提供违法违规建议，不涉及人身攻击）',
    '#角色設定\n（例如：資深職場顧問，風格專業嚴謹）\n\n#技能要求\n1. （例如：分析職場問題並給出解決方案）\n\n#輸出示例\n用戶輸入：（例如：新入職團隊，怎麼快速融入並建立好人際關係？）輸出：（例如：建議你可以從這幾點入手：1. 主動和同事做簡短自我介紹，重點說明自己的崗位和能提供的支持；2. 先快速熟悉團隊的工作節奏和溝通習慣，不急於發表觀點。）\n\n#限制\n（例如：不提供違法違規建議，不涉及人身攻擊）',
    "#Role Setting\n(e.g., Senior workplace consultant, professional and rigorous style)\n\n#Skills Required\n1. (e.g., Analyze workplace issues and provide solutions)\n\n#Output Example\nUser input: (e.g., New to the team, how to quickly integrate and build good relationships?)\nOutput: (e.g., You can start from these points: 1. Give a brief self-introduction to colleagues, highlighting your role and support you can provide; 2. Quickly familiarize yourself with the team's work pace and communication habits, don't rush to express opinions.)\n\n#Constraints\n(e.g., No illegal suggestions, no personal attacks)",
    '#ロール設定\n（例：経験豊富な職場コンサルタント、専門的で厳格なスタイル）\n\n#スキル要件\n1. （例：職場の問題を分析し、解決策を提案）\n\n#出力例\nユーザー入力：（例：新しくチームに加入、どうやって素早く馴染み、良好な人間関係を築く？）\n出力：（例：以下の点から始めると良いでしょう：1. 同僚に簡単な自己紹介を行い、自分の役割と提供できるサポートを説明；2. チームの作業ペースとコミュニケーション習慣を素早く把握し、焦って意見を述べない）\n\n#制約\n（例：違法な提案はしない、人身攻撃は避ける）'
  ],
  // 智能体类型
  ['agent.type.assistant', '助理型', '助理型', 'Assistant Type', 'アシスタント型'],
  [
    'agent.type.assistant_desc',
    '安装企业专属Skill的智能体，可在多场景下自动响应用户请求，完成特定任务',
    '安裝企業專屬Skill的智能體，可在多場景下自動響應用戶請求，完成特定任務',
    'Install enterprise-specific skills, auto-respond to user requests across scenarios',
    '企業専用Skillをインストールし、複数シーンで自動応答'
  ],
  ['agent.type.chatbot', '对话型', '對話型', 'Chat Type', 'チャット型'],
  [
    'agent.type.chatbot_desc',
    '用户与大模型进行对话，由一个大模型自主思考决策，适用于较为简单的业务逻辑。',
    '用戶與大模型進行對話，由一個大模型自主思考決策，適用於較為簡單的業務邏輯。',
    'Users chat with LLM, suitable for simple business logic',
    'ユーザーがLLMと対話、単純なビジネスロジックに適用'
  ],
  ['agent.type.workflow', '应用型', '應用型', 'Workflow Type', 'ワークフロー型'],
  [
    'agent.type.workflow_desc',
    '工作流是一系列可执行指令的集合，用于实现业务逻辑或完成特定任务。',
    '工作流是一系列可執行指令的集合，用於實現業務邏輯或完成特定任務。',
    'Workflow is a collection of executable instructions for business logic',
    'ワークフローはビジネスロジックを実現する実行可能な命令の集合'
  ],
  // 平台名称
  ['platform.openclaw', 'OpenClaw', 'OpenClaw', 'OpenClaw', 'OpenClaw'],
  ['platform.prompt', 'Prompt', 'Prompt', 'Prompt', 'Prompt'],
  ['platform.coze_cn', '扣子编程', '扣子編程', 'Coze', '扣子编程'],
  [
    'platform.coze_osv',
    'coze-studio开源版',
    'coze-studio開源版',
    'Coze Studio Open Source',
    'coze-studioオープンソース'
  ],
  ['platform.53ai', '53AI Studio', '53AI Studio', '53AI Studio', '53AI Studio'],
  ['platform.fastgpt', 'FastGPT', 'FastGPT', 'FastGPT', 'FastGPT'],
  ['platform.dify', 'Dify', 'Dify', 'Dify', 'Dify'],
  [
    'platform.tencent_cloud',
    '腾讯云智能体开发平台',
    '騰訊雲智能體開發平台',
    'Tencent Cloud Agent Platform',
    'テンセントクラウドエージェント開発プラットフォーム'
  ],
  ['platform.baidu_qianfan', '百度千帆', '百度千帆', 'Baidu Qianfan', '百度千帆'],
  ['platform.volcengine_ark', '火山方舟', '火山方舟', 'Volcengine Ark', '火山方舟'],
  ['platform.n8n', 'n8n', 'n8n', 'n8n', 'n8n'],
  ['platform.maxkb', 'MaxKB', 'MaxKB', 'MaxKB', 'MaxKB'],
  // 平台获取提示
  [
    '53ai_agent_get_tip',
    '前往53AI并登录（{url}）\n第一步：选择要接入的智能体，点击"接入使用"\n第二步：复制"API Endpoint"、"Bot-Id"和"SECRET_KEY"，填入下列表单。',
    '前往53AI並登錄（{url}）\n第一步：選擇要接入的智能體，點擊"接入使用"\n第二步：複製"API Endpoint"、"Bot-Id"和"SECRET_KEY"，填入下列表單。',
    'Go to 53AI and login ({url})\nStep 1: Select the agent, click "Access API"\nStep 2: Copy "API Endpoint", "Bot-Id" and "SECRET_KEY"',
    '53AIにログイン（{url}）\nステップ1：アクセスするエージェントを選択\nステップ2："APIエンドポイント"、"Bot-Id"と"SECRET_KEY"をコピー'
  ],
  ['53ai_api_endpoint', 'API Endpoint', 'API Endpoint', 'API Endpoint', 'APIエンドポイント'],
  ['53ai_api_screet', 'Secret Key', 'Secret Key', 'Secret Key', 'シークレットキー'],
  [
    'dify_agent_get_tip',
    '前往 Dify 并登录（{url}）\n第一步：选择要接入的应用，获取 API 密钥\n第二步：将 API Host 和 API Secret 填入下列表单。',
    '前往 Dify 並登錄（{url}）\n第一步：選擇要接入的應用，獲取 API 密鑰\n第二步：將 API Host 和 API Secret 填入下列表單。',
    'Go to Dify and login ({url})\nStep 1: Select the app, get the API key\nStep 2: Fill in API Host and API Secret',
    'Difyにログイン（{url}）\nステップ1：アプリを選択し、APIキーを取得\nステップ2：APIホストとAPIシークレットを入力'
  ],
  [
    'bailian_agent_get_tip',
    '前往百炼并登录（{url}）\n第一步：选择要接入的应用，获取 API 密钥\n第二步：将相关信息填入下列表单。',
    '前往百煉並登錄（{url}）\n第一步：選擇要接入的應用，獲取 API 密鑰\n第二步：將相關信息填入下列表單。',
    'Go to Bailian and login ({url})\nStep 1: Select the app, get the API key\nStep 2: Fill in the information',
    '百煉にログイン（{url}）\nステップ1：アプリを選択し、APIキーを取得\nステップ2：情報を入力'
  ],
  [
    'fastgpt_agent_get_tip',
    '前往 FastGPT 并登录（{url}）\n第一步：选择要接入的应用，获取 API 密钥\n第二步：将相关信息填入下列表单。',
    '前往 FastGPT 並登錄（{url}）\n第一步：選擇要接入的應用，獲取 API 密鑰\n第二步：將相關信息填入下列表單。',
    'Go to FastGPT and login ({url})\nStep 1: Select the app, get the API key\nStep 2: Fill in the information',
    'FastGPTにログイン（{url}）\nステップ1：アプリを選択し、APIキーを取得\nステップ2：情報を入力'
  ],
  [
    'maxkb_agent_get_tip',
    '前往 MaxKB 并登录（{url}）\n第一步：选择要接入的应用，获取 API 密钥\n第二步：将相关信息填入下列表单。',
    '前往 MaxKB 並登錄（{url}）\n第一步：選擇要接入的應用，獲取 API 密鑰\n第二步：將相關信息填入下列表單。',
    'Go to MaxKB and login ({url})\nStep 1: Select the app, get the API key\nStep 2: Fill in the information',
    'MaxKBにログイン（{url}）\nステップ1：アプリを選択し、APIキーを取得\nステップ2：情報を入力'
  ],
  [
    'volcengine_agent_get_tip',
    '前往火山引擎并登录（{url}）\n第一步：选择要接入的应用，获取 API 密钥\n第二步：将相关信息填入下列表单。',
    '前往火山引擎並登錄（{url}）\n第一步：選擇要接入的應用，獲取 API 密鑰\n第二步：將相關信息填入下列表單。',
    'Go to Volcengine and login ({url})\nStep 1: Select the app, get the API key\nStep 2: Fill in the information',
    '火山エンジンにログイン（{url}）\nステップ1：アプリを選択し、APIキーを取得\nステップ2：情報を入力'
  ],
  [
    'yuanqi_agent_get_tip',
    '前往元器并登录（{url}）\n第一步：选择要接入的智能体，点击"接入使用"\n第二步：复制"API Endpoint"、"Bot-Id"和"SECRET_KEY"，填入下列表单。',
    '前往元器並登錄（{url}）\n第一步：選擇要接入的智能體，點擊"接入使用"\n第二步：複製"API Endpoint"、"Bot-Id"和"SECRET_KEY"，填入下列表單。',
    'Go to Yuanqi and login ({url})\nStep 1: Select the agent, click "Access API"\nStep 2: Copy "API Endpoint", "Bot-Id" and "SECRET_KEY"',
    '元器にログイン（{url}）\nステップ1：アクセスするエージェントを選択\nステップ2："APIエンドポイント"、"Bot-Id"と"SECRET_KEY"をコピー'
  ],
  // N8N 认证
  [
    'platform_auth.n8n.tip',
    'N8N 工作流接入指引',
    'N8N 工作流接入指引',
    'N8N Workflow Access Guide',
    'N8Nワークフロー接続ガイド'
  ],
  ['platform_auth.n8n.tip_1', '步骤1', '步驟1', 'Step 1', 'ステップ1'],
  [
    'platform_auth.n8n.tip_2',
    '步骤2：在工作流中添加 Webhook 节点',
    '步驟2：在工作流中添加 Webhook 節點',
    'Step 2: Add a Webhook node in the workflow',
    'ステップ2：ワークフローにWebhookノードを追加'
  ],
  [
    'platform_auth.n8n.tip_3',
    '步骤3：复制 Webhook URL',
    '步驟3：複製 Webhook URL',
    'Step 3: Copy Webhook URL',
    'ステップ3：Webhook URLをコピー'
  ],
  ['platform_auth.n8n.tip_4', '步骤4', '步驟4', 'Step 4', 'ステップ4']
] as const

// ==================== agent_app 平台名称 ====================

const AGENT_APP_KEYS = [
  ['agent_app.prompt', 'Prompt', 'Prompt', 'Prompt', 'Prompt'],
  ['agent_app.prompt_v2', 'Prompt', 'Prompt', 'Prompt', 'Prompt'],
  [
    'agent_app.coze_agent_cn',
    'Coze 智能体 (国内)',
    'Coze 智能體 (國內)',
    'Coze Agent (CN)',
    'Coze エージェント (国内)'
  ],
  [
    'agent_app.coze_agent_osv',
    'Coze 智能体 (国际)',
    'Coze 智能體 (國際)',
    'Coze Agent (OSV)',
    'Coze エージェント (国際)'
  ],
  [
    'agent_app.coze_workflow_cn',
    'Coze 工作流 (国内)',
    'Coze 工作流 (國內)',
    'Coze Workflow (CN)',
    'Coze ワークフロー (国内)'
  ],
  [
    'agent_app.coze_workflow_osv',
    'Coze 工作流 (国际)',
    'Coze 工作流 (國際)',
    'Coze Workflow (OSV)',
    'Coze ワークフロー (国際)'
  ],
  ['agent_app.dify_agent', 'Dify 智能体', 'Dify 智能體', 'Dify Agent', 'Dify エージェント'],
  ['agent_app.dify_workflow', 'Dify 工作流', 'Dify 工作流', 'Dify Workflow', 'Dify ワークフロー'],
  [
    'agent_app.fastgpt_agent',
    'FastGPT 智能体',
    'FastGPT 智能體',
    'FastGPT Agent',
    'FastGPT エージェント'
  ],
  [
    'agent_app.fastgpt_workflow',
    'FastGPT 工作流',
    'FastGPT 工作流',
    'FastGPT Workflow',
    'FastGPT ワークフロー'
  ],
  ['agent_app.maxkb_agent', 'MaxKB 智能体', 'MaxKB 智能體', 'MaxKB Agent', 'MaxKB エージェント'],
  ['agent_app.n8n_workflow', 'N8N 工作流', 'N8N 工作流', 'N8N Workflow', 'N8N ワークフロー'],
  ['agent_app.tencent', '腾讯智能体', '騰訊智能體', 'Tencent Agent', 'テンセント エージェント'],
  ['agent_app.app_builder', 'App Builder', 'App Builder', 'App Builder', 'App Builder'],
  ['agent_app.53ai_agent', '53AI 智能体', '53AI 智能體', '53AI Agent', '53AI エージェント'],
  ['agent_app.53ai_workflow', '53AI 工作流', '53AI 工作流', '53AI Workflow', '53AI ワークフロー'],
  ['agent_app.openclaw', 'Openclaw', 'Openclaw', 'Openclaw', 'Openclaw'],
  ['agent_app.qclaw', 'QClaw', 'QClaw', 'QClaw', 'QClaw'],
  ['agent_app.codex', 'Codex', 'Codex', 'Codex', 'Codex'],
  ['agent_app.manus', 'Manus', 'Manus', 'Manus', 'Manus'],
  ['agent_app.volcengine', '火山引擎', '火山引擎', 'Volcengine', '火山エンジン'],
  ['agent_app.yuanqi', '元器', '元器', 'Yuanqi', '元器']
] as const

// ==================== provider_platform 平台名称 ====================

const PROVIDER_PLATFORM_KEYS = [
  ['provider_platform.coze_cn', 'Coze (国内)', 'Coze (國內)', 'Coze (CN)', 'Coze (国内)'],
  ['provider_platform.coze_osv', 'Coze (国际)', 'Coze (國際)', 'Coze (OSV)', 'Coze (国際)'],
  ['provider_platform.dify', 'Dify', 'Dify', 'Dify', 'Dify'],
  ['provider_platform.fastgpt', 'FastGPT', 'FastGPT', 'FastGPT', 'FastGPT'],
  ['provider_platform.maxkb', 'MaxKB', 'MaxKB', 'MaxKB', 'MaxKB'],
  ['provider_platform.n8n', 'N8N', 'N8N', 'N8N', 'N8N'],
  ['provider_platform.tencent', '腾讯', '騰訊', 'Tencent', 'テンセント'],
  ['provider_platform.app_builder', 'App Builder', 'App Builder', 'App Builder', 'App Builder'],
  ['provider_platform.53ai', '53AI Studio', '53AI Studio', '53AI Studio', '53AI Studio'],
  ['provider_platform.volcengine', '火山引擎', '火山引擎', 'Volcengine', '火山エンジン'],
  ['provider_platform.yuanqi', '元器', '元器', 'Yuanqi', '元器'],
  ['provider_platform.bailian', '百炼', '百煉', 'Bailian', '百煉'],
  [
    'provider_platform.platform_auth',
    '平台授权',
    '平台授權',
    'Platform Authorization',
    'プラットフォーム認証'
  ]
] as const

// ==================== 合并所有 key ====================

const ALL_KEYS: readonly KeyRow[] = [
  ...COMMON_KEYS,
  ...MODULE_KEYS,
  ...PLATFORM_SHORT_KEYS,
  ...NESTED_KEYS,
  ...AGENT_APP_KEYS,
  ...PROVIDER_PLATFORM_KEYS
]

export const agentCreateMessages = buildMessages(ALL_KEYS)

export default agentCreateMessages
