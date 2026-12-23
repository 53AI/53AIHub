import { useState, useEffect, useRef, forwardRef, useImperativeHandle, useMemo, useCallback } from "react";
import { Button, Tooltip, Checkbox, message, Typography } from "antd";
import { Dropdown, SafeImage } from "@km/shared-components-react";
import type { MenuProps } from "antd";
import { t } from "@/locales";
import { buildKnowledgeFileUrl } from "@/utils/router";
import { getPublicPath } from "@/utils/config";
import { SvgIcon } from "@km/shared-components-react";
import { Sender, MessageMenu, ShareHeader } from "@/components/Chat";
import {
  FeedbackPanel,
  RagHeader, SpecifiedFiles,
  Chunk,
  ThinkKnowledge,
  ChatConfigProvider
} from "@km/shared-business/chat";
import { AddAnswerAsMd, addAnswerAsMdApi } from "@/components/Chat";
import { ModelView } from "@/components/Model/view";
import { ChatHistoryDrawer } from "./components/ChatHistoryDrawer";
import {
  BubbleList,
  BubbleListRef,
  BubbleUser,
  BubbleAssistant,
} from "@km/hub-ui-x-react";
import { useFileConversationStore } from "./conversation";
import { useUserStore } from "@/stores/modules/user";
import { useEnterpriseStore } from "@/stores/modules/enterprise";
import { useSpaceStore } from "@/stores/modules/space";
import { usePoll } from "@/hooks/usePoll";
import {
  useChatMessages,
  useChatSend,
  useChatFeedback,
  useChatShare,
} from "@km/shared-business/chat";
import { buildAgentModelOptions, getGreetingByTime } from "@km/shared-utils";
import { GROUP_TYPE } from "@/constants/group";
import { RUN_STATUS } from "@/constants/chunk";
import agentsApi from "@/api/modules/agents";
import filesApi from "@/api/modules/files";
import promptApi from "@/api/modules/prompt";
import chunksApi from "@/api/modules/chunks";
import { markdownPreview } from "@/components/Markdown/helper";
import "./Chat.css";

interface ModelItem {
  id: number;
  value: string;
  channel_id: number;
  channel_type: number;
  model: string;
  type: "deep_reasoning" | "fast_reasoning";
  name: string;
  icon: string;
  temperature: number;
}

interface ChatProps {
  agentInfo: any;
  fileInfo: any;
  autoSelectEnabled?: boolean;
  onOpenAi?: () => void;
  /** 消息分享链接的来源类型：file=知识库文档，record=安心录录音 */
  shareFrom?: "file" | "record";
}

export interface ChatRef {
  send: (data: { textContent: string; from?: string }) => void;
  collapse: () => void;
}

const ChatAssistant = forwardRef<ChatRef, ChatProps>(
  ({ agentInfo, fileInfo, autoSelectEnabled = false, onOpenAi, shareFrom = "file" }, ref) => {
    const userStore = useUserStore();
    const convStore = useFileConversationStore();
    const spaceStore = useSpaceStore();
    const locale = useEnterpriseStore((state) => state.language);

    // 使用 hooks
    const {
      state: messageState,
      loadMessageList,
      handleLoadListMore: handleLoadListMoreBase,
      handleRegenerate: handleRegenerateBase,
      handleSourceReferenceHover: handleSourceReferenceHoverBase,
      renderSource: renderSourceBase,
      handleOpenKnow,
      clearMessageList,
      updateMessageList,
    } = useChatMessages({ limit: 20, supportSpecifiedContent: true });

    const { sendMessage: sendMessageBase, handleStop: handleStopBase } =
      useChatSend();

    const {
      loadFeedbackConfig,
      handleClickFeedbackBtn: handleClickFeedbackBtnBase,
      handleToggleFeedbackBtn,
      handleCloseFeedback,
      handleSubmitFeedback,
      resetFeedbackSuccessState,
    } = useChatFeedback();

    const {
      state: shareState,
      isShareMode,
      handleSelectAll: handleSelectAllBase,
      handleOpenShare: handleOpenShareBase,
      handleSelectMessage,
      handleCreateShare: handleCreateShareBase,
    } = useChatShare();

    const [isStreaming, setIsStreaming] = useState(false);
    const [model, setModel] = useState("");
    const [showHistory, setShowHistory] = useState(false);
    const [networkSearch, setNetworkSearch] = useState(false);
    const [slideContent, setSlideContent] = useState("");
    const [isCollapsed, setIsCollapsed] = useState(true);
    const [summaryLoading, setSummaryLoading] = useState(false);
    const [showThinkKnowledge, setShowThinkKnowledge] = useState(false);
    const [viewportWidth, setViewportWidth] = useState(
      typeof window !== "undefined" ? window.innerWidth : 1920,
    );
    const [textContent, setTextContent] = useState("");

    const [agentModels, setAgentModels] = useState<ModelItem[]>([]);
    const [quickCommands, setQuickCommands] = useState<any[]>([]);
    // 模型列表是否已加载完成（含加载失败）。地图节点点击等场景会在 ChatAssistant 挂载后
    // 立即自动发送，早于 loadModels 异步返回；发送前据此等待，避免误报"暂无模型"。
    const modelsLoadedRef = useRef(false);
    // 镜像最新 currentModel，供发送闭包（可能是挂载首帧的旧闭包）读取
    const currentModelRef = useRef<any>(null);

    const addAnswerAsMdRef = useRef<any>(null);
    const chunkRef = useRef<any>(null);
    const chunkSourceRef = useRef<HTMLElement | null>(null);
    const thinkKnowledgeRef = useRef<any>(null);
    const bubbleListRef = useRef<BubbleListRef>(null);
    // sendMessage 每次渲染重建，而 quick-command 的 window 监听只在挂载时注册一次，
    // 若直接闭包引用会拿到首帧的旧 sendMessage（currentModel 恒为 undefined）。
    // 用 ref 中转，保证监听回调始终调用最新一次渲染的 sendMessage。
    const sendMessageRef = useRef<any>(null);
    useEffect(() => {
      sendMessageRef.current = sendMessage;
    });

    const greeting = useMemo(() => getGreetingByTime(), []);

    const currentModel = useMemo(() => {
      return agentModels.find((item) => item.value === model);
    }, [agentModels, model]);
    useEffect(() => {
      currentModelRef.current = currentModel;
    });

    const currentConv = useMemo(() => {
      return convStore.currentConversation();
    }, [convStore.current_conversationid]);

    const commands = useMemo(() => {
      return slideContent || autoSelectEnabled ? [] : quickCommands;
    }, [slideContent, autoSelectEnabled, quickCommands]);

    const showCommandLength = useMemo(() => {
      if (isCollapsed) return 2;
      return viewportWidth <= 1600 ? 3 : 4;
    }, [isCollapsed, viewportWidth]);

    const loadModels = async () => {
      if (!agentInfo?.agent_id) {
        modelsLoadedRef.current = true;
        return;
      }

      try {
        const res = await agentsApi.models.list(agentInfo.agent_id);
        const deepThinkingConfig = agentInfo.settings?.deep_thinking_config || {
          temperature: 0.5,
        };
        const fastReasoningConfig = agentInfo.settings
          ?.fast_reasoning_config || {
          temperature: 0.5,
        };
        // 约定第 2 个(index===1)为深度思考模型（与 Vue 版本保持一致）
        const models = buildAgentModelOptions({
          models: res.agent_models,
          deepConfig: deepThinkingConfig,
          fastConfig: fastReasoningConfig,
          deepName: t("chat.deep_thinking"),
          fastName: t("chat.fast_response"),
        });

        if (models.length) {
          setModel((models[0] as ModelItem).value);
        }
        setAgentModels(models);
      } catch (error) {
        console.error("Failed to load models:", error);
      } finally {
        modelsLoadedRef.current = true;
      }
    };

    const loadQuickCommands = async () => {
      try {
        const res = await promptApi.list({
          group_type: GROUP_TYPE.KM_FILE_CHAT_QUICK_COMMAND,
          limit: 100,
        });
        setQuickCommands(res.prompts || []);
      } catch (error) {
        console.error("Failed to load quick commands:", error);
      }
    };

    const loadSlideCommands = async () => {
      try {
        const res = await promptApi.list({
          group_type: GROUP_TYPE.KM_FILE_CHAT_SLIDE_COMMAND,
          limit: 100,
        });
        window.dispatchEvent(
          new CustomEvent("viewer-event", {
            detail: { type: "menu", data: res.prompts || [] },
          }),
        );
      } catch (error) {
        console.error("Failed to load slide commands:", error);
      }
    };

    const handleNewChat = () => {
      convStore.setCurrentState(convStore.current_agentid, 0, false);
      clearMessageList();
    };

    const onSelectConversation = (conversationId: string) => {
      convStore.setCurrentState(
        convStore.current_agentid,
        conversationId,
        false,
      );
      setShowHistory(false);
      loadMessageList(conversationId);
    };

    const createConversation = async (question: string) => {
      const currentConversation = convStore.currentConversation();
      if (currentConversation?.conversation_id) return currentConversation;

      // 文档引用统一（v0.4.2 §3.2 / §3.4）：始终走 document_type + document_id，
      // 不再使用旧 file_id 字段。wiki/file 由 fileInfo.document_type 决定。
      const documentType = fileInfo?.document_type === "wiki" ? "wiki" : "file";
      const documentId = fileInfo?.id;
      const documentRef =
        typeof documentId === "string" && documentId.length > 0
          ? { documentType: documentType as "file" | "wiki", documentId }
          : undefined;
      
      const conversation = await convStore.createConversation(
        agentInfo?.agent_id,
        question,
        documentRef,
      );

      convStore.addConversation({
        ...conversation,
        id: conversation.conversation_id,
        virtual_id: (currentConversation as any)?.virtual_id,
      });
      convStore.setCurrentState(
        agentInfo?.agent_id,
        conversation.conversation_id,
        false,
      );

      return conversation;
    };

    const sendMessage = async (
      question: string,
      links: any[] = [],
      options: any = {},
      overrideOptions?: { networkSearch?: boolean },
    ) => {
      if (isStreaming || !question.trim()) return;
      // 模型列表可能仍在加载（地图节点点击等场景会在 ChatAssistant 挂载后立即自动发送，
      // 早于 loadModels 异步返回）。先等待加载完成；加载完成后仍无可用模型才提示"暂无模型"。
      const loadedWaitStart = Date.now();
      while (!modelsLoadedRef.current && Date.now() - loadedWaitStart < 10000) {
        await new Promise((r) => setTimeout(r, 50));
      }
      const resolvedModel = currentModelRef.current;
      if (!resolvedModel) {
        message.warning(t("chat.no_model_config"));
        return;
      }

      // 文档引用统一（v0.4.2 §3.4 / §5.4）：
      // - wiki 单文档：调用方显式选择 wikis 通道，不把 wiki 页面作为 file link 发送；
      //   同时用 completion_params 覆盖 message_file_id（wiki hashid 不应作为 message_file_id）。
      // - file / 其它：保持原 fileLinks 行为。
      const isWikiDoc = fileInfo?.document_type === "wiki";
      const fileLinks =
        fileInfo?.id && !isWikiDoc
          ? [
              {
                id: fileInfo.id,
                name: fileInfo.name,
                icon: fileInfo.icon,
                library_id: fileInfo.library_id,
              },
            ]
          : links;
      console.log(fileInfo)
      const wikis = isWikiDoc && fileInfo?.id
        ? [{ id: fileInfo.id, wikiType: "page" as const, title: fileInfo.name, name: fileInfo.name, slug: fileInfo.slug, space_id: fileInfo.space_id  }]
        : undefined;
      // Wiki 单文档模式（§5.4）：通过 knowledgeSource.state.wiki 触发 buildKnowledgeSourcePayload
      // 生成 wiki_search_config（enabled + wiki_page_ids），与 wikis 数组保持一致。
      const knowledgeSource = isWikiDoc
        ? { state: { wiki: true } }
        : undefined;

      setShowHistory(false);
      setSlideContent("");

      await createConversation(question);

      setIsStreaming(true);

      const agent_id = agentInfo?.agent_id;
      // 参考Vue版本：直接从store获取conversation_id，避免useMemo异步更新问题
      const conversation_id = convStore.currentConversation()?.conversation_id;
      const completion_params = agentInfo?.configs?.completion_params;
      const modelId = resolvedModel?.id || "";

      try {
        await sendMessageBase({
          question,
          agent_id,
          conversation_id: conversation_id as number,
          modelId,
          thinkingMode: resolvedModel.type === "deep_reasoning" ? 2 : 1,
          completion_params: {
            ...completion_params,
            temperature: resolvedModel?.temperature,
            // Wiki 单文档模式：message_file_id 仅对 file 单文档模式有意义；
            // wiki 由 wiki_search_config.wiki_page_ids 携带（§5.4 要求不传 file_ids）。
            ...(isWikiDoc ? { message_file_id: undefined } : {}),
          },
          messageList: messageState.messageList,
          links: fileLinks,
          wikis,
          knowledgeSource,
          networkSearch,
          library: undefined,
          agentInfo: {
            ...agentInfo,
            settings: {
              ...agentInfo.settings,
              wiki_search_setting: {
                enable: true
              },
            }
          },
          fileInfo,
          options: {
            prompt: options.prompt,
            text: options.text,
          },
          onMessageListChange: updateMessageList,
        });
      } catch (err: any) {
        console.log(err);
      } finally {
        setIsStreaming(false);
      }
    };

    const handleSend = (data: { textContent: string; from?: string, specifiedContent?: string }) => {
      const { textContent: content, from, specifiedContent = '' } = data;
      if (from === "map") {
        setTextContent(content);
      }
      if (!content.trim()) return;

      if (!agentInfo?.agent_id) {
        message.warning(t("chat.no_available_agent"));
        return;
      }

      const processedContent =
        from === "map"
          ? `${t("library.explain_knowledge_point")}："${content}"`
          : content;

      sendMessage(processedContent, [], {
        prompt: slideContent || specifiedContent,
        text: slideContent || specifiedContent,
      });
    };

    const handleStop = () => {
      handleStopBase();
      setIsStreaming(false);
    };

    const handleRegenerate = (message: any) => {
      if (isStreaming) return;
      handleRegenerateBase(message, handleSend);
    };

    const handleClickFeedbackBtn = async (
      msg: any,
      type: "satisfied" | "unsatisfied",
    ) => {
      // 先关闭其他消息的反馈面板
      updateMessageList((list: any[]) =>
        list.map((item) =>
          item.id !== msg.id ? { ...item, feedbackVisible: false } : item,
        ),
      );
      // 然后更新当前消息
      const updatedMsg = await handleClickFeedbackBtnBase(msg, type);
      updateMessageList((list: any[]) =>
        list.map((item) => (item.id === updatedMsg.id ? updatedMsg : item)),
      );
    };

    const handleOpenKnowWrapper = (msg: any) => {
      handleOpenKnow(msg, thinkKnowledgeRef, setShowThinkKnowledge);
    };

    // 加载更多消息
    const handleLoadListMore = async (done: () => void): Promise<void> => {
      const conversationId = currentConv?.conversation_id;
      if (!conversationId) return done();
      return handleLoadListMoreBase(done, String(conversationId));
    };

    // 来源引用悬浮处理
    const handleSourceReferenceHover = (data: any, msg: any) => {
      handleSourceReferenceHoverBase(data, msg, chunkRef, chunkSourceRef);
    };

    // Chunk 详情获取回调
    const handleFetchChunkDetail = useCallback(async (chunkId: string) => {
      const chunk = await chunksApi.get(Number(chunkId));
      return {
        content: chunk.content,
        token_count: chunk.token_count,
        chunk_index: chunk.chunk_index,
      };
    }, []);

    // Markdown 渲染回调
    const handleRenderMarkdown = useCallback(
      async (element: HTMLDivElement, content: string) => {
        await markdownPreview(element, content);
      },
      []
    );

    // 来源编号渲染
    const renderSource = (type: string, number: number, msg: any) => {
      return renderSourceBase(type, number, msg);
    };

    const handleAddAsMd = (msg: any) => {
      addAnswerAsMdRef.current?.open({
        answer: msg.answer,
        question: msg.question,
      });
    };

    const handleQuickCommand = (promptId: string) => {
      const command = commands.find((item) => item.prompt_id === promptId);
      if (!command) return;
      sendMessage(command.name, [], {
        prompt: command.content?.replace(/\{划词内容\}/g, slideContent),
        text: slideContent,
      });
    };

    const handleChangeModel = (modelValue: string) => {
      setModel(modelValue);
    };

    const handleChangeNetworkSearch = () => {
      if (!slideContent) return;
      setNetworkSearch(!networkSearch);
    };

    const modelMenuItems: MenuProps["items"] = useMemo(() => {
      return agentModels.map((item) => ({
        key: item.value,
        label: (
          <div
            className={`w-full h-9 flex items-center gap-2 ${item.value === model ? "text-[#2563EB]" : "text-[#1D1E1F]"}`}
          >
            <SvgIcon name={item.icon} />
            <span className="text-sm whitespace-nowrap">{item.name}</span>
            <ModelView
              showIcon={false}
              channelId={item.channel_id}
              model={item.model}
            />
            {item.value === model && <SvgIcon name="check-one" />}
          </div>
        ),
        onClick: () => handleChangeModel(item.value),
      }));
    }, [agentModels, model]);

    const handleResize = useCallback(() => {
      setViewportWidth(window.innerWidth);
    }, []);

    const onSelectionChange = useCallback((event: any) => {
      const { text } = event.detail;
      setSlideContent(text);
    }, []);

    const onQuickCommand = useCallback(
      (event: any) => {
        const { name, prompt, text } = event.detail;
        sendMessageRef.current(name, [], {
          prompt: prompt?.replace(/\{划词内容\}/g, text),
          text,
        });
        onOpenAi?.();
      },
      [onOpenAi],
    );

    // Poll for summary/questions generation
    const { start: startPoll, stop: stopPoll } = usePoll(async () => {
      setSummaryLoading(true);
      const currentFileInfo = fileInfo || { summary: "", questions: [] };

      // Wiki 单文档模式：跳过 summary/questions 生成（v0.4.2 §3.4）
      if (currentFileInfo.document_type === "wiki") {
        stopPoll();
        setSummaryLoading(false);
        return;
      }

      if (currentFileInfo.summary && currentFileInfo.questions?.length > 0) {
        stopPoll();
        setSummaryLoading(false);
      } else if (
        [RUN_STATUS.SUCCESS, RUN_STATUS.FAILED].includes(
          currentFileInfo.cleaning_info?.status,
        )
      ) {
        try {
          const res = await filesApi.generateQuestionAndSummary(
            currentFileInfo.id,
          );
          if (res.status !== "pending") {
            stopPoll();
            setSummaryLoading(false);
            spaceStore.loadFile(currentFileInfo.id, true);
          }
        } catch (error) {
          console.error("Failed to generate questions and summary:", error);
        }
      }
    }, 1000);

    const handleSelectAll = () => handleSelectAllBase(messageState.messageList);
    const handleOpenShare = handleOpenShareBase;
    // useChatShare 没有独立的 close：handleOpenShare 无参调用是 toggle（SHARE → CHAT）。
    // 这里显式限定为「仅退出」，避免状态不同步时把未进入的分享模式又打开。
    const handleCancelShare = () => {
      if (isShareMode) handleOpenShare();
    };
    const handleCreateShare = () => {
      handleCreateShareBase(
        currentConv?.conversation_id || "",
        shareFrom,
        fileInfo?.name,
        spaceStore.space?.name,
      );
    };

    useImperativeHandle(ref, () => ({
      send: handleSend,
      collapse: () => setIsCollapsed((prev) => !prev),
    }));

    useEffect(() => {
      loadModels();
      loadFeedbackConfig("file_chat");
      loadQuickCommands();
      loadSlideCommands();

      window.addEventListener("selection-change", onSelectionChange as any);
      window.addEventListener("quick-command", onQuickCommand as any);
      window.addEventListener("resize", handleResize);
      // MarkdownViewer 是 lazy 组件，slide commands 派发时 listener 还没注册；
      // highlighter-ready 触发后重新派发，覆盖 MarkdownViewer 异步加载窗口。
      const onHighlighterReady = () => loadSlideCommands();
      window.addEventListener("highlighter-ready", onHighlighterReady);

      // Wiki 单文档模式（v0.4.2 §3.4 / §5.4）：Wiki 页面是结构化知识，
      // 不需要走"摘要 + 推荐问题"生成流程；summary/questions 由 Wiki 自身维护。
      const isWikiDoc = fileInfo?.document_type === "wiki";
      if (
        !isWikiDoc &&
        (agentInfo?.settings?.generate_summary?.enable ||
          agentInfo?.settings?.generate_suggested_questions?.enable)
      ) {
        startPoll();
      }

      return () => {
        window.removeEventListener(
          "selection-change",
          onSelectionChange as any,
        );
        window.removeEventListener("quick-command", onQuickCommand as any);
        window.removeEventListener("resize", handleResize);
        window.removeEventListener("highlighter-ready", onHighlighterReady);
        handleStop();
        stopPoll();
      };
    }, []);

    return (
      <div className="h-full flex flex-col bg-white overflow-hidden relative pt-5 file-chat">
        {isShareMode && (
          <ShareHeader
            selectAll={shareState.selectAll}
            selectMessageIds={shareState.selectMessageIds}
            customClass="w-full px-5"
            onSelectAll={handleSelectAll}
            onCreateShare={handleCreateShare}
            onCancel={handleCancelShare}
          />
        )}

        <BubbleList
          ref={bubbleListRef}
          autoScroll={true}
          messages={messageState.messageList}
          className="flex-1"
          mainClass="mx-5"
          enablePullUp={messageState.hasMore && !messageState.isLoadingMore}
          onPullUp={handleLoadListMore}
        >
          {/* Header - 对齐 Vue #header slot */}
          {!isShareMode && (
            <>
              {!textContent ? (
                <h3 className="text-lg text-[#1D1E1F]">
                  {greeting}，{" "}
                  {userStore.info?.nickname || userStore.info?.username}
                </h3>
              ) : (
                <div className="relative">
                  <div className="absolute top-1/2 -translate-y-1/2 left-0 text-xs flex items-center gap-1">
                    <div className="size-2 bg-[#2563EB] rounded-full" />
                    {t("library.knowledge_point")}
                  </div>
                  <h3 className="text-center text-lg text-[#1D1E1F]">
                    {textContent}
                  </h3>
                </div>
              )}

              {fileInfo?.summary &&
                agentInfo?.settings?.generate_summary?.enable && (
                  <BubbleAssistant
                    type="assistant"
                    content={fileInfo.summary}
                    alwaysShowMenu
                  />
                )}

              {summaryLoading && (
                <div className="my-5 h-5 flex items-center justify-center">
                  <SvgIcon name="loading" className="animate-spin" />
                </div>
              )}

              {!summaryLoading && (
                <div className="border-b border-dashed mt-3 mb-5" />
              )}

              {!!fileInfo?.questions?.length &&
                agentInfo?.settings?.generate_suggested_questions?.enable && (
                  <div className="flex flex-col gap-2 mb-5">
                    <div className="text-sm text-[#939499]">试试这样问：</div>
                    {fileInfo.questions.map((item: string, index: number) => (
                      <div key={index}>
                        <div
                          className="inline-flex h-9 px-3 rounded-lg border items-center cursor-pointer hover:bg-[#E1E2E3]"
                          onClick={() => handleSend({ textContent: item })}
                        >
                          <div className="text-sm text-[#1D1E1F] truncate">
                            {item}
                          </div>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
            </>
          )}

          {/* Message Items - 对齐 Vue #item slot */}
          {messageState.messageList.map((msg, index) => (
            <div key={msg.id}>
              {/* 用户消息气泡 */}
              <div
                className={`flex items-center gap-5 rounded-xl ${isShareMode ? "mb-4 px-3 py-4 bg-[#F5F5F5]" : ""}`}
                onClick={() => handleSelectMessage(msg)}
              >
                {isShareMode && (
                  <Checkbox
                    checked={shareState.selectMessageIds.includes(msg.id)}
                  />
                )}
                <div className="flex-1">
                  <BubbleUser
                    content={msg.question}
                    files={msg.user_files}
                    messageStyle={
                      {
                        "--hubx-color-bg-message": "#EBF1FF",
                      } as React.CSSProperties
                    }
                    header={
                      msg.specified_content ? (
                        <SpecifiedFiles
                          files={msg.specified_files}
                          content={msg.specified_content}
                        />
                      ) : undefined
                    }
                    menu={
                      !isShareMode ? (
                        <MessageMenu type="user" content={msg.question} />
                      ) : undefined
                    }
                  />
                </div>
              </div>

              {/* AI助手消息气泡 */}
              <div
                className={`flex items-center gap-5 rounded-xl ${isShareMode ? "mb-4 px-3 py-4 bg-[#F5F5F5]" : ""}`}
                onClick={() => handleSelectMessage(msg)}
              >
                {isShareMode && (
                  <Checkbox
                    checked={shareState.selectMessageIds.includes(msg.id)}
                  />
                )}
                <div className="flex-1 overflow-hidden">
                  <BubbleAssistant
                    content={msg.answer}
                    reasoning={msg.reasoning_content}
                    reasoningExpanded={msg.reasoning_expanded}
                    streaming={msg.loading}
                    alwaysShowMenu={
                      index === messageState.messageList.length - 1
                    }
                    renderSource={(type: string, number: number) =>
                      renderSource(type, number, msg)
                    }
                    sourceIds={(msg.rag_stats?.chunks || msg.rag_stats?.document_search?.chunks || [])
                      .map((chunk: any) => chunk.source_key || chunk.source || chunk.reference_id || chunk.source_id)
                      .filter(Boolean)}
                    sourceEnabled
                    showError={msg.error}
                    onSourceReferenceClick={(data: any) =>
                      handleSourceReferenceHover(data, msg)
                    }
                    header={
                      msg.rag_stats ? (
                        <RagHeader
                          ragStats={msg.rag_stats}
                          loading={msg.loading}
                          ragSearchText={msg.rag_search_text}
                          specifiedContent={msg.specified_content}
                          showLibraryCount={false}
                          onOpenKnow={() => handleOpenKnowWrapper(msg)}
                        />
                      ) : undefined
                    }
                    menu={
                      (!msg.loading ||
                        msg.feedbackVisible ||
                        msg.feedbackSuccessful) &&
                      !isShareMode ? (
                        <MessageMenu
                          type="assistant"
                          content={msg.answer}
                          feedbackType={msg.feedback_type}
                          features={{ share: true, feedback: true, addAsFile: true }}
                          onRegenerate={() => handleRegenerate(msg)}
                          onFeedback={(type) =>
                            handleClickFeedbackBtn(msg, type)
                          }
                          onShare={() => handleOpenShare(msg)}
                          onAddAsFile={() => handleAddAsMd(msg)}
                        />
                      ) : undefined
                    }
                    error={
                      <div className="text-[#262626]">
                        {t("agent.error_tip")}
                        <span
                          className="text-blue-500 cursor-pointer underline ml-1"
                          onClick={() => {
                            updateMessageList((list: any[]) =>
                              list.map((item) =>
                                item.id === msg.id
                                  ? { ...item, showErrorDetails: !item.showErrorDetails }
                                  : item,
                              ),
                            );
                          }}
                        >
                          {t("agent.error_details")}
                        </span>
                        {msg.showErrorDetails && (
                          <div className="mt-2 whitespace-pre-wrap break-words text-red-500">
                            {msg.answer}
                          </div>
                        )}
                      </div>
                    }
                  />
                  <FeedbackPanel
                    visible={msg.feedbackVisible || false}
                    feedbackType={msg.feedback_type}
                    feedbackTypeOptions={msg.feedbackTypeOptions || new Map()}
                    submitBtnDisabled={msg.submitBtnDisabled ?? true}
                    feedbackSuccessful={msg.feedbackSuccessful || false}
                    description={msg.description || ""}
                    onClose={() => {
                      const updatedMsg = handleCloseFeedback(msg);
                      updateMessageList((list: any[]) =>
                        list.map((item) =>
                          item.id === updatedMsg.id ? updatedMsg : item,
                        ),
                      );
                    }}
                    onToggle={(key) => {
                      const updatedMsg = handleToggleFeedbackBtn(msg, key);
                      updateMessageList((list: any[]) =>
                        list.map((item) =>
                          item.id === updatedMsg.id ? updatedMsg : item,
                        ),
                      );
                    }}
                    onSubmit={async () => {
                      const updatedMessage = await handleSubmitFeedback(msg);
                      updateMessageList((list: any[]) =>
                        list.map((item) =>
                          item.id === updatedMessage.id ? updatedMessage : item,
                        ),
                      );
                      // 2秒后重置成功状态
                      setTimeout(() => {
                        const resetMsg =
                          resetFeedbackSuccessState(updatedMessage);
                        updateMessageList((list: any[]) =>
                          list.map((item) =>
                            item.id === resetMsg.id ? resetMsg : item,
                          ),
                        );
                      }, 2000);
                    }}
                    onDescriptionChange={(value) => {
                      updateMessageList((list: any[]) =>
                        list.map((item) =>
                          item.id === msg.id
                            ? { ...item, description: value }
                            : item,
                        ),
                      );
                    }}
                  />
                </div>
              </div>
            </div>
          ))}
        </BubbleList>

        {/* Input Area */}
        {!isShareMode && (
          <div className="flex-none mx-5">
            {/* Quick Commands */}
            <div className="flex items-center gap-2 mb-2">
              <div className="flex-1 flex gap-2 overflow-hidden">
                {commands.slice(0, showCommandLength).map((item) => (
                  <Tooltip key={item.prompt_id} title={item.name}>
                    <div
                      className="max-w-32 h-8 px-4 flex items-center gap-1 rounded-full border cursor-pointer text-[#1D1E1F] hover:bg-[#F5F5F7] overflow-hidden"
                      onClick={() => handleQuickCommand(item.prompt_id)}
                    >
                      <Typography.Text ellipsis={{ tooltip: item.name }} className="text-sm">{item.name}</Typography.Text>
                    </div>
                  </Tooltip>
                ))}
                {commands.length > showCommandLength && (
                  <Dropdown
                    menu={{
                      items: commands.slice(showCommandLength).map((item) => ({
                        key: item.prompt_id,
                        label: item.name,
                        onClick: () => handleQuickCommand(item.prompt_id),
                      })),
                    }}
                    trigger={["click"]}
                    placement="topLeft"
                  >
                    <div className="h-8 px-2 flex items-center justify-center gap-1 rounded-full border cursor-pointer text-[#1D1E1F] hover:bg-[#F5F5F7]">
                      <SvgIcon name="more-v" />
                    </div>
                  </Dropdown>
                )}
              </div>
              <div className="flex items-center gap-2">
                <Tooltip title="新建对话">
                  <div
                    className="size-8 border rounded flex items-center justify-center cursor-pointer hover:bg-[#F5F5F7]"
                    onClick={handleNewChat}
                  >
                    <SvgIcon name="add-chat" />
                  </div>
                </Tooltip>
                <Tooltip title="查看历史对话">
                  <div
                    className="size-8 border rounded flex items-center justify-center cursor-pointer hover:bg-[#F5F5F7]"
                    onClick={() => setShowHistory(true)}
                  >
                    <SvgIcon name="history" />
                  </div>
                </Tooltip>
              </div>
            </div>

            <Sender
              showAt={false}
              placeholder={t("chat.input_placeholder")}
              loading={isStreaming}
              onSend={(data) =>
                handleSend({
                  textContent: data.pureTextContent || data.textContent || "",
                })
              }
              onStop={handleStop}
              header={
                <>
                  {slideContent && (
                    <div className="h-7 px-2 rounded-md bg-[#F3F4F6] flex items-center gap-2 text-[#4F5052] overflow-hidden mb-2">
                      <SvgIcon className="flex-none" name="corner-down-right" />
                      <Typography.Text ellipsis={{ tooltip: slideContent }} className="!block flex-1 text-sm">{slideContent}</Typography.Text>
                      <Button
                        type="text"
                        size="small"
                        icon={<SvgIcon name="close" />}
                        onClick={() => setSlideContent("")}
                      />
                    </div>
                  )}
                  {!slideContent && fileInfo && (
                    <div className="h-7 px-2 rounded-md bg-[#F3F4F6] flex items-center gap-2 text-[#4F5052] overflow-hidden mb-2">
                      <SvgIcon
                        className="flex-none text-[#999999]"
                        name="corner-down-right"
                      />
                      { fileInfo?.document_type === 'wiki' ? <div className="size-5 flex-shrink-0 rounded bg-[#EDF3FF] flex items-center justify-center text-[#2563EB]">
              <SvgIcon name="doc-detail" size={16} />
            </div> :<SafeImage src={fileInfo.icon} className="size-4" alt="" /> }
                      <Typography.Text ellipsis={{ tooltip: fileInfo.name }} className="!block text-sm">{fileInfo.name}</Typography.Text>
                    </div>
                  )}
                </>
              }
              extras={
                <div className="flex items-center gap-1">
                  <Dropdown
                    menu={{ items: modelMenuItems }}
                    trigger={["click"]}
                    placement="topLeft"
                  >
                    <div className="max-w-52 h-8 px-4 flex items-center justify-center gap-1 rounded-full border border-[#E3EEFF] bg-[#F3F8FF] cursor-pointer text-[#2563EB] overflow-hidden">
                      {currentModel ? (
                        <>
                          <SvgIcon name={currentModel.icon} />
                          <span className="text-sm whitespace-nowrap">
                            {currentModel.name}
                          </span>
                        </>
                      ) : (
                        <span>{t("chat.select_model")}</span>
                      )}
                      <SvgIcon name="down-one-filled" size={12} />
                    </div>
                  </Dropdown>

                  {agentInfo?.settings?.web_search_setting?.enable &&
                    slideContent && (
                      <div
                        className={`h-8 px-4 flex items-center justify-center gap-1 rounded-full border cursor-pointer border-[#E3EEFF] ${
                          networkSearch
                            ? "text-[#2563EB] bg-[#F3F8FF]"
                            : "text-[#999999]"
                        }`}
                        onClick={handleChangeNetworkSearch}
                      >
                        <SvgIcon name="network" />
                        <span className="text-sm whitespace-nowrap">
                          {t("chat.web_search")}
                        </span>
                      </div>
                    )}
                </div>
              }
            />

            <div className="h-10 flex items-center justify-center text-xs text-[#999999]">
              回答内容均由AI生成，仅供参考
            </div>
          </div>
        )}

        {/* Chunk popup */}
        <Chunk
          ref={chunkRef}
          virtualRef={chunkSourceRef}
          fetchChunkDetail={handleFetchChunkDetail}
          renderMarkdown={handleRenderMarkdown}
        />

        {/* Think Knowledge sidebar */}
        {showThinkKnowledge && (
          <ThinkKnowledge
            className="w-[418px] border-l fixed right-0 top-0 bottom-0"
            onClose={() => setShowThinkKnowledge(false)}
            ref={thinkKnowledgeRef}
          />
        )}

        {/* History drawer */}
        {showHistory && (
          <ChatHistoryDrawer
            open={showHistory}
            agentId={agentInfo?.agent_id}
            documentRef={
              fileInfo?.id
                ? {
                    documentType:
                      fileInfo?.document_type === "wiki" ? "wiki" : "file",
                    documentId: fileInfo.id,
                  }
                : null
            }
            onClose={() => setShowHistory(false)}
            onConversation={onSelectConversation}
          />
        )}

        {/* Add Answer as MD（包 ChatConfigProvider 提供 shared i18n 的 t） */}
        <ChatConfigProvider lang={locale}>
          <AddAnswerAsMd
            ref={addAnswerAsMdRef}
            api={addAnswerAsMdApi}
            buildFileUrl={buildKnowledgeFileUrl}
            folderIcon={
              <SafeImage
                src={"/images/file/folder.png"}
                className="size-6"
                alt=""
              />
            }
          />
        </ChatConfigProvider>
      </div>
    );
  },
);

ChatAssistant.displayName = "ChatAssistant";

export { ChatAssistant };
export default ChatAssistant;
