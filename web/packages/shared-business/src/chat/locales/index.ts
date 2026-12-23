/**
 * Chat 模块语言包
 */
import { buildMessages, type KeyRow } from '../../locales'

const CHAT_KEYS: readonly KeyRow[] = [
  // 会话相关
  ['chat.new_conversation', '新建会话', '新建會話', 'New conversation', '新しい会話'],
  ['chat.history_conversation', '历史会话', '歷史會話', 'History', '履歴'],
  [
    'chat.search_conversation',
    '搜索会话标题',
    '搜索會話標題',
    'Search conversation title',
    '会話タイトルを検索'
  ],
  [
    'chat.no_search_results',
    '无匹配会话',
    '無匹配會話',
    'No matching conversations',
    '一致する会話がありません'
  ],
  ['chat.edit_conversation', '重命名会话', '重命名會話', 'Rename conversation', '会話名変更'],
  [
    'chat.conversation_confirm_delete',
    '确认删除会话？',
    '確認刪除會話？',
    'Confirm delete conversation?',
    '会話を削除しますか？'
  ],
  [
    'chat.conversation_deleted',
    '会话已删除',
    '會話已刪除',
    'Conversation deleted',
    '会話が削除されました'
  ],
  [
    'chat.conversation_title_placeholder',
    '请输入会话标题',
    '請輸入會話標題',
    'Enter conversation title',
    '会話タイトルを入力'
  ],
  ['chat.no_title', '无标题', '無標題', 'No title', 'タイトルなし'],
  ['chat.no_description', '暂无描述', '暫無描述', 'No description', '説明なし'],
  [
    'chat.error_tip',
    '智能体报错，请检查智能体相关配置',
    '智慧體報告錯誤，請檢查智慧體相關配置',
    'The agent reported an error. Please check the configuration.',
    'エージェントがエラーを報告しました。設定を確認してください。'
  ],
  ['chat.error_details', '点击查看详情', '點擊查看詳情', 'Click to view details', '詳細を表示'],
  [
    'chat.select_feedback_option',
    '请选择至少一个反馈选项',
    '請選擇至少一個反饋選項',
    'Please select at least one feedback option',
    '少なくとも1つのフィードバックオプションを選択してください'
  ],
  ['chat.deep_thinking', '深度思考', '深度思考', 'Deep Thinking', '深層思考'],
  ['chat.fast_response', '快速回答', '快速回答', 'Quick Response', '迅速な回答'],
  ['chat.select_model', '选择模型', '選擇模型', 'Select Model', 'モデルを選択'],
  ['chat.online_search', '联网搜索', '聯網搜索', 'Online Search', 'ウェブ検索'],
  ['chat.knowledge_graph', '知识图谱', '知識圖譜', 'Knowledge Graph', 'ナレッジグラフ'],
  ['chat.wiki', 'Wiki', 'Wiki', 'Wiki', 'Wiki'],
  [
    'chat.select_from_library',
    '从知识库选择',
    '從知識庫選擇',
    'Select from library',
    'ライブラリから選択'
  ],
  [
    'chat.select_from_knowledge',
    '选择指定内容',
    '選擇指定內容',
    'Select specific content',
    '指定した内容を選択'
  ],
  // 使用指引相关
  ['chat.usage_guide', '使用指引', '使用指引', 'Usage Guide', '使用ガイド'],
  ['chat.usage_case', '使用案例', '使用案例', 'Use Cases', '使用例'],
  ['chat.usage_scene', '使用场景', '使用場景', 'Usage Scenarios', '使用シーン'],
  ['chat.usage_channel', '使用渠道', '使用渠道', 'Usage Channel', '使用チャンネル'],
  ['chat.input', '输入', '輸入', 'Input', '入力'],
  ['chat.output', '输出', '輸出', 'Output', '出力'],
  ['chat.start_generate', '开始生成', '開始生成', 'Start Generate', '生成開始'],
  [
    'chat.completion_empty_desc',
    '采用AI大模型智能生成内容，输入需求即可一键成文，快去试试吧',
    '執行後查看結果',
    'Run to see results',
    '実行後に結果を表示'
  ],
  ['chat.workflow_error', '工作流错误', '工作流錯誤', 'Workflow error', 'ワークフローエラー'],
  // 消息相关
  [
    'chat.input_placeholder',
    '输入消息...',
    '輸入消息...',
    'Type a message...',
    'メッセージを入力...'
  ],
  ['chat.send', '发送', '發送', 'Send', '送信'],
  ['chat.stop', '停止', '停止', 'Stop', '停止'],
  ['chat.regenerate', '重新生成', '重新生成', 'Regenerate', '再生成'],
  ['chat.edit_resend', '编辑并重新发送', '編輯並重新發送', 'Edit & resend', '編集して再送信'],
  [
    'chat.edit_placeholder',
    '修改提问内容...',
    '修改提問內容...',
    'Edit your question...',
    '質問を編集...'
  ],
  ['chat.failed_tip', '请求失败', '請求失敗', 'Request failed', 'リクエスト失敗'],
  [
    'chat.no_available_agent',
    '暂无可用智能体',
    '暫無可用智能體',
    'No available agent',
    '利用可能なエージェントなし'
  ],
  [
    'chat.loading_messages',
    '加载消息...',
    '加載消息...',
    'Loading messages...',
    'メッセージを読み込み中...'
  ],
  [
    'chat.loading_more',
    '正在加载更早的消息...',
    '正在加載更早的消息...',
    'Loading earlier messages...',
    '以前のメッセージを読み込み中...'
  ],
  ['chat.load_more', '加载更多', '加載更多', 'Load more', 'もっと読み込む'],
  ['chat.no_messages', '暂无消息', '暫無消息', 'No messages', 'メッセージなし'],
  ['chat.no_more', '没有更多了', '沒有更多了', 'No more', 'これ以上ありません'],
  ['library.all_knowledge', '全部知识', '全部知識', 'All Knowledge', 'すべてのナレッジ'],
  [
    'knowledge.document_file',
    '知识文档',
    '知識文檔',
    'Knowledge Documents',
    'ナレッジドキュメント'
  ],
  [
    'index.select_knowledge_range',
    '选择知识范围',
    '選擇知識範圍',
    'Select knowledge range',
    'ナレッジ範囲を選択'
  ],
  [
    'chat.ai_disclaimer',
    '回答内容均由AI生成，仅供参考',
    '回答內容均由AI生成，僅供參考',
    'AI-generated content is for reference only',
    'AI生成の内容は参考用です'
  ],
  [
    'chat.quotation',
    '引用 {{count}} 篇资料作为参考',
    '引用 {{count}} 篇資料作為參考',
    'Referenced {{count}} sources',
    '{{count}}件のソースを参照'
  ],
  [
    'chat.quotation_doc',
    '引用了 {{count}} 篇知识文档',
    '引用了 {{count}} 篇知識文檔',
    'Referenced {{count}} knowledge documents',
    '{{count}}件のナレッジドキュメントを参照'
  ],
  [
    'chat.quotation_wiki',
    '引用了 {{count}} 篇 Wiki',
    '引用了 {{count}} 篇 Wiki',
    'Referenced {{count}} Wiki articles',
    '{{count}}件のWikiを参照'
  ],
  [
    'chat.quotation_mixed',
    '引用了 {{docCount}} 篇知识文档、{{wikiCount}} 篇 Wiki',
    '引用了 {{docCount}} 篇知識文檔、{{wikiCount}} 篇 Wiki',
    'Referenced {{docCount}} knowledge documents and {{wikiCount}} Wiki articles',
    '{{docCount}}件のナレッジドキュメントと{{wikiCount}}件のWikiを参照'
  ],
  [
    'chat.quotation_summary',
    '引用了 {{items}}',
    '引用了 {{items}}',
    'Referenced {{items}}',
    '{{items}}を参照'
  ],
  [
    'chat.quotation_doc_item',
    '{{count}} 篇知识文档',
    '{{count}} 篇知識文檔',
    '{{count}} knowledge documents',
    '{{count}}件のナレッジドキュメント'
  ],
  [
    'chat.quotation_wiki_item',
    '{{count}} 篇 Wiki',
    '{{count}} 篇 Wiki',
    '{{count}} Wiki articles',
    '{{count}}件のWiki'
  ],
  [
    'chat.quotation_web_item',
    '{{count}} 个网页',
    '{{count}} 個網頁',
    '{{count}} web pages',
    '{{count}}件のウェブページ'
  ],
  [
    'chat.like_feedback',
    '你觉得什么是满意的？',
    '你覺得什麼是滿意的？',
    'What do you find satisfactory?',
    'どの点が満足ですか？'
  ],
  [
    'chat.dislike_feedback',
    '你觉得什么是不满意的？',
    '你覺得什麼是不滿意的？',
    'What do you find unsatisfactory?',
    'どの点が不満ですか？'
  ],
  [
    'chat.submit_success',
    '谢谢你的反馈，我们会变得更好',
    '謝謝你的反饋，我們會變得更好',
    'Thank you for helping us become better.',
    'いただいたフィードバックをもとに、より良くなれるよう努めます。ありがとうございました。'
  ],
  [
    'chat.feedback_placeholder',
    '(可选)告诉我们更多关于你的使用体验',
    '(可選)告訴我們更多關於你的使用體驗',
    '(Optional) Tell us more about your experience',
    '(任意)詳細をお聞かせください'
  ],
  // 操作
  ['action.del', '删除', '刪除', 'Delete', '削除'],
  ['action.rename', '重命名', '重命名', 'Rename', '名前変更'],
  ['action.cancel', '取消', '取消', 'Cancel', 'キャンセル'],
  ['action.confirm', '确认', '確認', 'Confirm', '確認'],
  ['action.share', '分享', '分享', 'Share', '共有'],
  ['action.copy', '复制', '複製', 'Copy', 'コピー'],
  [
    'action.copy_markdown',
    '复制为Markdown',
    '複製為Markdown',
    'Copy As Markdown',
    'Markdownとしてコピー'
  ],
  ['action.copy_text', '复制为文本', '複製為文本', 'Copy As Text', 'テキストとしてコピー'],
  ['action.add', '添加', '添加', 'Add', '追加'],
  ['action.add_as_file', '添加到', '添加到', 'add to', '～に追加する'],
  ['action.save_success', '已保存', '已保存', 'Saved', '保存されました'],
  ['action.save_failed', '保存失败', '保存失敗', 'Save failed', '保存に失敗しました'],
  ['library.add_to', '添加到', '新增至', 'Add to', '追加先'],
  [
    'library.can_add_to',
    '可添加到有编辑权限的知识库目录下',
    '可新增至有編輯權限的知識庫目錄下',
    'Can be added to the knowledge base directories with edit permissions',
    '編集権限のある知識ベースディレクトリに追加できます'
  ],
  ['library.team_space', '团队空间', '團隊空間', 'Team Space', 'チームスペース'],
  ['library.no_space', '暂无空间', '暫無空間', 'No Spaces', 'スペースがありません'],
  ['library.name', '知识库', '知識庫', 'Knowledge Base', 'ナレッジベース'],
  [
    'library.no_library',
    '暂无知识库',
    '暫無知識庫',
    'No Knowledge Bases',
    '知識ベースがありません'
  ],
  ['library.no_folder', '暂无目录', '暫無目錄', 'No Directories', 'ディレクトリがありません'],
  [
    'library.root_folder',
    '知识库根目录',
    '知識庫根目錄',
    'Root Directory of Knowledge Base',
    '知識ベースルートディレクトリ'
  ],
  ['library.create_folder', '新建文件夹', '新建文件夾', 'New Folder', '新しいフォルダを作成'],
  [
    'library.select_folder_first',
    '请选择目录',
    '請選擇目錄',
    'Please select a folder',
    'フォルダを選択してください'
  ],
  [
    'library.input_folder_name',
    '请输入文件夹名称',
    '請輸入文件夾名稱',
    'Please enter a folder name',
    'フォルダ名を入力してください'
  ],
  ['library.create_success', '创建成功', '創建成功', 'Created successfully', '作成しました'],
  ['library.untitled_folder', '无标题文件夹', '無標題文件夾', 'Untitled Folder', '無題のフォルダ'],
  ['chat.satisfied', '满意', '滿意', 'Satisfied', '満足'],
  ['chat.unsatisfied', '不满意', '不滿意', 'Unsatisfied', '不満'],
  ['action.view', '查看', '查看', 'View', '表示'],
  ['action.delete', '删除', '刪除', 'Delete', '削除'],
  ['action.retry', '重试', '重試', 'Retry', '再試行'],
  ['action.restart', '重新开始', '重新開始', 'Restart', '再開'],
  ['action.copied', '已复制', '已複製', 'Copied', 'コピーされました'],
  ['action.copy_success', '已复制', '已複製', 'Copied', 'コピーされました'],
  ['action.copy_failed', '复制失败', '複製失敗', 'Copy failed', 'コピー失敗'],
  // 研究任务触发来源卡片
  ['research.trigger_email', '收到邮件', '收到郵件', 'Email received', 'メールを受信'],
  [
    'research.trigger_webhook',
    '收到 Webhook',
    '收到 Webhook',
    'Webhook received',
    'Webhook を受信'
  ],
  ['research.trigger_view_raw', '查看原始数据', '查看原始數據', 'View raw data', '元データを表示'],
  ['research.trigger_hide_raw', '收起原始数据', '收起原始數據', 'Hide raw data', '元データを隠す'],
  ['research.trigger_sender', '发件人', '寄件人', 'From', '差出人'],
  [
    'research.trigger_copied',
    '已复制到剪贴板',
    '已複製到剪貼簿',
    'Copied to clipboard',
    'クリップボードにコピーしました'
  ],
  ['research.trigger_pretty', '展开格式化', '展開格式化', 'Pretty print', '整形表示'],
  ['research.trigger_compact', '压缩', '壓縮', 'Compact', '圧縮'],
  ['action.click_upload', '点击上传', '點擊上傳', 'Click Upload', 'クリックアップロード'],
  ['action.submit', '提交', '提交', 'Submit', '送信'],
  ['action.favorite', '收藏', '收藏', 'Favorite', 'お気に入り'],
  ['action.unfavorite', '取消收藏', '取消收藏', 'Unfavorite', 'お気に入り解除'],
  // 文件相关
  [
    'file.file_size',
    '上传文件大小最大{size}MB',
    '上傳文件大小最大{size}MB',
    'File size must be less than {size}MB',
    'ファイルサイズは{size}MB以下でなければなりません'
  ],
  [
    'file.file_format',
    '支持格式：{format}',
    '支持格式：{format}',
    'Supported formats: {format}',
    'サポートする形式：{format}'
  ],
  // 错误
  ['error.unknown', '未知错误', '未知錯誤', 'Unknown error', '不明なエラー'],
  [
    'error.not_found_url',
    '未找到有效链接',
    '未找到有效鏈接',
    'URL not found',
    '有効なURLが見つかりません'
  ],
  // Agent 相关
  [
    'agent.loading',
    '加载 Agent 信息...',
    '加載 Agent 信息...',
    'Loading agent...',
    'エージェントを読み込み中...'
  ],
  [
    'agent.not_found',
    '无法获取 Agent 信息',
    '無法獲取 Agent 信息',
    'Agent not found',
    'エージェントが見つかりません'
  ],
  // 通用
  ['common.no_data', '暂无数据', '暫無數據', 'No data', 'データなし'],
  ['common.language', '语言', '語言', 'Language', '言語'],
  ['common.related_agent', '相关智能体', '相關智能體', 'Related Agents', '関連エージェント'],
  ['related_scene.title', '相关场景', '相關場景', 'Related Scenes', '関連シーン'],
  ['related_scene.next_step', '下一步操作', '下一步操作', 'Next Step', '次のステップ'],
  ['source.chunk_title', '引用片段', '引用片段', 'Citation', '引用箇所'],
  ['source.knowledge_title', '知识库引用', '知識庫引用', 'Knowledge References', 'ナレッジ参照'],
  ['source.view_document', '查看文档', '查看文档', 'View Document', 'ドキュメントを表示'],
  [
    'source.knowledge_search_data',
    '知识搜问数据源',
    '知識搜問數據源',
    'Knowledge Search Data Source',
    'ナレッジ検索データソース'
  ],
  ['source.no_search_results', '暂无搜索结果', '暫無搜索結果', 'No search results', '検索結果なし'],
  ['source.knowledge_graph', '知识图谱', '知識圖譜', 'Knowledge Graph', 'ナレッジグラフ'],
  ['source.entity_relation', '实体关系', '實體關係', 'Entity relations', 'エンティティ関係'],
  ['source.associated_corpus', '关联语料', '關聯語料', 'Associated corpus', '関連コーパス'],
  ['source.fullscreen', '全屏', '全螢幕', 'Fullscreen', '全画面表示'],
  ['source.exit_fullscreen', '缩小', '縮小', 'Exit fullscreen', '縮小'],
  ['form.input_placeholder', '请输入', '請輸入', 'Please enter', '入力してください'],
  ['form.select_placeholder', '请选择', '請選擇', 'Please select', '選択してください'],
  // 分享相关
  ['action.select_all', '全选', '全選', 'Select All', '全選択'],
  ['action.unselect_all', '取消全选', '取消全選', 'Unselect All', '取消全選択'],
  ['action.copy_link', '复制链接', '複製連結', 'Copy Link', 'リンクをコピー'],
  [
    'share.selected_count',
    '已选择 ${count} 条消息',
    '已選擇 ${count} 條消息',
    'Selected ${count} messages',
    '${count}件のメッセージを選択'
  ],
  [
    'share.create_success',
    '分享链接已复制',
    '分享連結已複製',
    'Share link copied',
    '共有リンクをコピーしました'
  ],
  // 技能运行相关
  [
    'skill.identifying_intent',
    '正在识别意图...',
    '正在識別意圖...',
    'Identifying intent...',
    '意図を識別中...'
  ],
  ['skill.loading', '技能加载完成', '技能加載完成', 'Skill loaded', 'スキル読み込み完了'],
  ['skill.thinking', '思考中...', '思考中...', 'Thinking...', '思考中...'],
  ['skill.thinking_complete', '思考完成', '思考完成', 'Thinking complete', '思考完了'],
  ['skill.execute_complete', '执行完成', '執行完成', 'Execution complete', '実行完了'],
  // Openclaw
  [
    'chat.openclaw_welcome_hint',
    '现在就在下方输入第一条消息，无需任何繁琐配置，直接开启对话。',
    '現在就在下方輸入第一條消息，無需任何繁瑣配置，直接開啟對話。',
    'Enter your first message below to start the conversation - no setup required.',
    '最初のメッセージを入力して会話を始めましょう。設定は不要です。'
  ],
  // Timeout
  ['chat.timeout_title', '提示', '提示', 'Notice', 'お知らせ'],
  [
    'chat.timeout_message',
    '聊天对话已超时，请创建新对话',
    '聊天對話已超時，請創建新對話',
    'Chat session timed out, please start a new conversation',
    'チャットセッションがタイムアウトしました。新しい会話を開始してください。'
  ],
  ['chat.timeout_ok', '全新对话', '全新對話', 'Create New Conversation', '新しい会話を開始'],
  // Graph 图谱相关
  ['graph.knowledge_graph', '知识图谱', '知識圖譜', 'Knowledge Graph', 'ナレッジグラフ'],
  ['graph.view', '查看图谱', '查看圖譜', 'View Graph', 'グラフを表示'],
  ['graph.no_data', '暂无图谱数据', '暫無圖譜數據', 'No graph data', 'グラフデータなし'],
  [
    'graph.extract_first',
    '请先对文档进行知识图谱抽取',
    '請先對文檔進行知識圖譜抽取',
    'Please extract knowledge graph from documents first',
    '先にドキュメントからナレッジグラフを抽出してください'
  ],
  ['graph.uncategorized', '未分类', '未分類', 'Uncategorized', '未分類'],
  [
    'graph.search_entity',
    '请输入实体名称',
    '請輸入實體名稱',
    'Enter entity name',
    'エンティティ名を入力'
  ],
  ['graph.fit_view', '自适应', '自適應', 'Fit view', 'フィット'],
  // ProcessFlow 过程流相关
  [
    'process.intent_classification.running',
    '意图理解中...',
    '意圖理解中...',
    'Understanding intent...',
    '意図を理解中...'
  ],
  [
    'process.intent_classification.completed',
    '意图理解完成',
    '意圖理解完成',
    'Intent understood',
    '意図理解完了'
  ],
  ['process.intent_label.chitchat', '闲聊类问题', '閒聊類問題', 'Casual conversation', '雑談'],
  [
    'process.intent_label.simple_rag',
    '单文档事实查询',
    '單文件事實查詢',
    'Single-document fact lookup',
    '単一ドキュメントの事実確認'
  ],
  [
    'process.intent_label.complex_agent',
    '多步骤任务',
    '多步驟任務',
    'Multi-step task',
    '複数ステップのタスク'
  ],
  ['process.intent_label.use_skill', '技能任务', '技能任務', 'Skill task', 'スキルタスク'],
  ['process.intent_label.stats_count', '统计查询', '統計查詢', 'Statistics query', '統計クエリ'],
  ['process.intent_label.rag', '知识检索', '知識檢索', 'Knowledge retrieval', 'ナレッジ検索'],
  [
    'process.knowledge_search.running',
    '智能检索中...',
    '智能檢索中...',
    'Searching...',
    '検索中...'
  ],
  [
    'process.knowledge_search.completed',
    '智能检索完成',
    '智能檢索完成',
    'Search complete',
    '検索完了'
  ],
  [
    'process.skill_load.running',
    '技能加载中...',
    '技能加載中...',
    'Loading skill...',
    'スキル読み込み中...'
  ],
  [
    'process.skill_load.completed',
    '技能加载完成',
    '技能加載完成',
    'Skill loaded',
    'スキル読み込み完了'
  ],
  ['process.llm_delta.running', '思考中...', '思考中...', 'Thinking...', '思考中...'],
  ['process.llm_delta.completed', '思考完成', '思考完成', 'Thinking complete', '思考完了'],
  [
    'process.tool_execution.running',
    '技能执行中...',
    '技能執行中...',
    'Executing skill...',
    'スキル実行中...'
  ],
  [
    'process.tool_execution.completed',
    '技能执行完成',
    '技能執行完成',
    'Skill execution complete',
    'スキル実行完了'
  ],
  [
    'process.hide_process',
    '隐藏任务执行过程',
    '隱藏任務執行過程',
    'Hide execution process',
    '実行プロセスを非表示'
  ],
  [
    'process.show_process',
    '显示任务执行过程',
    '顯示任務執行過程',
    'Show execution process',
    '実行プロセスを表示'
  ],
  [
    'process.graph_found',
    '从知识图谱中检索到实体关系',
    '從知識圖譜中檢索到實體關係',
    'Found entity relations in knowledge graph',
    'ナレッジグラフからエンティティ関係を検出'
  ],
  [
    'process.knowledge_found',
    '从知识库中检索到',
    '從知識庫中檢索到',
    'Found in knowledge base: ',
    'ナレッジベースから検出: '
  ],
  ['process.knowledge_libraries', '个知识库', '個知識庫', ' knowledge bases', '件のナレッジベース'],
  ['process.knowledge_documents', '篇知识文档', '篇知識文檔', ' documents', '件のドキュメント'],
  [
    'process.web_found',
    '从联网搜索中检索到',
    '從聯網搜索中檢索到',
    'Found from web search: ',
    'ウェブ検索から検出: '
  ],
  ['process.web_pages', '个相关网页', '個相關網頁', ' relevant pages', '件の関連ページ'],
  ['process.wiki_found', '从 Wiki 中检索到', '從 Wiki 中檢索到', 'From Wiki: ', 'Wikiから: '],
  ['process.wiki_documents', '篇 Wiki', '篇 Wiki', ' Wiki articles', '件のWiki'],
  ['process.copied', '已复制', '已複製', 'Copied', 'コピーしました'],
  ['process.tool_running', '执行中...', '執行中...', 'Executing...', '実行中...'],
  ['process.tool_completed', '执行完成', '執行完成', 'Execution complete', '実行完了'],
  ['process.output', '输出', '輸出', 'Output', '出力'],
  ['process.bash', '命令', '命令', 'Bash', 'Bash'],
  // Query Expansion 问题拆解
  [
    'process.query_expansion.running',
    '正在拆解复杂问题...',
    '正在拆解複雜問題...',
    'Breaking down question...',
    '問題を分解中...'
  ],
  [
    'process.query_expansion.completed',
    '问题拆解完成',
    '問題拆解完成',
    'Question broken down',
    '問題分解完了'
  ],
  [
    'process.query_expansion.user_question',
    '用户问题',
    '用戶問題',
    'User question',
    'ユーザー質問'
  ],
  ['process.query_expansion.expanded', '拆解问题', '拆解問題', 'Expanded queries', '展開クエリ'],
  ['process.query_expansion.keywords', '关键词', '關鍵詞', 'Keywords', 'キーワード'],
  // Scope Narrowing 范围收敛
  [
    'process.scope_narrowing.running',
    '正在收敛查询范围...',
    '正在收斂查詢範圍...',
    'Narrowing scope...',
    '範囲を絞り込み中...'
  ],
  [
    'process.scope_narrowing.completed',
    '查询范围收敛完成',
    '查詢範圍收斂完成',
    'Scope narrowed',
    '範囲絞り込み完了'
  ],
  ['process.scope_narrowing.converged_to', '已收敛至', '已收斂至', 'Converged to', '絞り込み先'],
  [
    'process.scope_narrowing.libraries',
    '个知识库',
    '個知識庫',
    ' knowledge bases',
    '件のナレッジベース'
  ],
  // Agentic RAG & Multimodal & Batch QA 扩展步骤
  [
    'process.document_read.running',
    '正在精读文档...',
    '正在精讀文檔...',
    'Reading document section...',
    'ドキュメントを精読中...'
  ],
  [
    'process.document_read.completed',
    '文档精读完成',
    '文檔精讀完成',
    'Document section read',
    'ドキュメント精読完了'
  ],
  [
    'process.visual_extraction.running',
    '正在解析图片内容...',
    '正在解析圖片內容...',
    'Analyzing image...',
    '画像内容を解析中...'
  ],
  [
    'process.visual_extraction.completed',
    '图片内容解析完成',
    '圖片內容解析完成',
    'Image analyzed',
    '画像内容の解析完了'
  ],
  [
    'process.batch_qa_progress.running',
    '正在分批核对题目...',
    '正在分批核對題目...',
    'Processing batch questions...',
    'バッチ質問を処理中...'
  ],
  [
    'process.batch_qa_progress.completed',
    '批量核对完成',
    '批量核對完成',
    'Batch verification complete',
    'バッチ検証完了'
  ],
  ['process.search_queries', '检索词', '檢索詞', 'Queries', '検索クエリ'],
  [
    'process.summary_duration',
    '已思考 {{seconds}} 秒',
    '已思考 {{seconds}} 秒',
    'Thought for {{seconds}}s',
    '{{seconds}}秒思考'
  ],
  [
    'process.summary_rounds',
    '已检索 {{rounds}} 轮',
    '已檢索 {{rounds}} 輪',
    '{{rounds}} search rounds',
    '{{rounds}}回検索'
  ],
  [
    'process.summary_sources',
    '参考 {{count}} 篇资料',
    '參考 {{count}} 篇資料',
    '{{count}} sources',
    '{{count}}件の資料'
  ],
  // 推荐问题
  [
    'chat.suggested_questions',
    '你可以问：',
    '你可以問：',
    'You can ask:',
    'あなたは聞くことができます：'
  ],
  // RAG 相关
  [
    'rag.web_search_found',
    '搜索到{{count}}篇网络资料',
    '搜索到{{count}}篇網絡資料',
    'Found {{count}} web pages',
    '{{count}}件のウェブページを検出'
  ],
  [
    'rag.library_search_found',
    '搜索到{{libraryCount}}个知识库{{fileCount}}篇资料',
    '搜索到{{libraryCount}}個知識庫{{fileCount}}篇資料',
    'Found {{libraryCount}} knowledge bases, {{fileCount}} documents',
    '{{libraryCount}}件のナレッジベース、{{fileCount}}件のドキュメントを検出'
  ],
  [
    'rag.search_complete',
    '已完成对文档的搜索',
    '已完成對文檔的搜索',
    'Search complete',
    '検索完了'
  ],
  [
    'rag.analyzed_knowledge',
    '已分析指定知识',
    '已分析指定知識',
    'Analyzed specified knowledge',
    '指定されたナレッジを分析'
  ],
  // 时间分类
  ['time.today', '今天', '今天', 'Today', '今日'],
  ['time.yesterday', '昨天', '昨天', 'Yesterday', '昨日'],
  ['time.within_7_days', '7天内', '7天內', 'Last 7 days', '過去7日間'],
  ['time.over_7_days', '7天前', '7天前', 'Over 7 days ago', '7日前']
]

export const chatMessages = buildMessages(CHAT_KEYS)

export default chatMessages
