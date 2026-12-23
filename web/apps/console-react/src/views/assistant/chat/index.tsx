import { useState, Suspense, lazy, useRef, useMemo } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Spin, Switch } from "antd";
import { PageLayoutContent, PageLayoutTabs } from "@/components/PageLayout";
import { t } from "@/locales";
import type { AgentInfo } from "@/api/modules/agents/index";
import { AGENT_USAGES } from "@/constants/agent";
import { SafeImage } from "@km/shared-components-react";
import "./index.css";

const Setting = lazy(() => import("./Setting"));
const Feedback = lazy(() => import("./Feedback"));
const Statistic = lazy(() => import("./Statistic"));

export function ChatPage() {
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const [activeTab, setActiveTab] = useState("setting");
  const [agentChat, setAgentChat] = useState<AgentInfo | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const settingRef = useRef<any>(null);

  // 录音场景：usage=5、from=recording；知识库场景：默认 KM_FILE_CHAT、from=knowledge
  const usageParam = searchParams.get("usage");
  const fromParam = searchParams.get("from");
  const agentUsage = usageParam ? Number(usageParam) : AGENT_USAGES.KM_FILE_CHAT;
  const isFromRecording = fromParam === "recording";

  const handleBack = () => {
    navigate(isFromRecording ? "/recording" : "/knowledge?tab=assistant");
  };

  const handleStatusChange = (enable: boolean) => {
    if (settingRef.current?.handleStatusChange) {
      settingRef.current.handleStatusChange(enable);
    }
  };

  const onAgentChange = (agent: AgentInfo) => {
    setAgentChat(agent);
  };

  const handleLoading = (loading: boolean) => {
    setIsLoading(loading);
  };

  const tabs = useMemo(
    () => [
      {
        key: "setting",
        label: t("agent.app_setting"),
        children: (
          <Suspense fallback={<Spin />}>
            <Setting
              ref={settingRef}
              agentUsage={agentUsage}
              onAgentChange={onAgentChange}
              onLoading={handleLoading}
            />
          </Suspense>
        ),
      },
      {
        key: "statistic",
        label: t("agent.app_statistic"),
        children: (
          <Suspense fallback={<Spin />}>
            <Statistic agentId={agentChat?.agent_id} />
          </Suspense>
        ),
      },
      {
        key: "feedback",
        label: t("agent.app_feedback"),
        children: (
          <Suspense fallback={<Spin />}>
            <Feedback agentId={agentChat?.agent_id} />
          </Suspense>
        ),
      },
    ],
    [agentChat?.agent_id, agentUsage],
  );

  return (
    <PageLayoutContent
      header={{
        title: isFromRecording ? t("module.recording") : t("module.knowledge_space"),
        back: true,
        onBack: handleBack,
      }}
      scrollable={false}
    >
      <Spin
        spinning={isLoading}
        classNames={{
          root: "h-full",
          container: "h-full flex flex-col",
        }}
      >
        <div className="flex items-center justify-between gap-4 mb-4 px-4 pt-4">
          <SafeImage
            className="flex-none w-[60px] h-[60px]"
            src={"/images/document-app/chat.png"}
            alt=""
          />
          <div className="flex-1">
            <h2 className="text-2xl text-primary font-normal m-0">
              {t(
                agentUsage === AGENT_USAGES.RESEARCH
                  ? "module.research_assistant"
                  : "module.document_assistant",
              )}
            </h2>
            <p className="text-sm text-placeholder mt-1 mb-0">
              {t(
                agentUsage === AGENT_USAGES.RESEARCH
                  ? "module.research_assistant_desc"
                  : "module.document_assistant_desc",
              )}
            </p>
          </div>
          {activeTab === "setting" && agentChat && (
            <div className="flex items-center gap-1">
              <Switch
                checked={agentChat.enable}
                onChange={handleStatusChange}
              />
              <span className="text-sm text-brand">
                {agentChat.enable ? t("action_enable") : t("action_disable")}
              </span>
            </div>
          )}
        </div>
        <PageLayoutTabs
          className="flex-1 min-h-0"
          tabs={tabs}
          activeKey={activeTab}
          onTabChange={setActiveTab}
          embedded
          tabsClassName="[&_.ant-tabs-nav]:px-4"
        />
      </Spin>
    </PageLayoutContent>
  );
}

export default ChatPage;
