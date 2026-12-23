import { useEffect, useState } from "react";
import { t } from "@/locales";
import { useSearchParams } from "react-router-dom";
import { PageLayoutTabs } from "@/components/PageLayout";
import { SpacePage } from "@/views/space";
import { KnowledgeDocumentSetting } from "./document-setting";
import { KnowledgeCleaningPolicy } from "./cleaning-pipeline";
import { KnowledgeGraphPipeline } from "./graph-pipeline";
import { KnowledgeModel } from "./model";
import GraphTemplateList from "./graph";
import { AssistantPage } from "@/views/assistant";

const TAB_KEYS = [
  "space",
  "document-setting",
  "cleaning-pipeline",
  "graph-pipeline",
  "graph",
  "model",
  "assistant",
] as const;

const resolveTab = (raw: string | null): string => {
  if (raw && (TAB_KEYS as readonly string[]).includes(raw)) return raw;
  return TAB_KEYS[0];
};

export function KnowledgePage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const [activeTab, setActiveTab] = useState<string>(() =>
    resolveTab(searchParams.get("tab")),
  );

  const handleTabChange = (key: string) => {
    setActiveTab(key);
    setSearchParams({ tab: key });
  };

  // URL 上的 tab 缺失或非法时落到第一个 tab
  useEffect(() => {
    const next = resolveTab(searchParams.get("tab"));
    setActiveTab((prev) => (prev === next ? prev : next));
  }, [searchParams]);

  const tabs = [
    { key: "space", label: t("module.space"), children: <SpacePage /> },
    {
      key: "document-setting",
      label: t("module.document-setting"),
      children: <KnowledgeDocumentSetting />,
    },
    {
      key: "cleaning-pipeline",
      label: t("module.cleaning_pipeline"),
      children: <KnowledgeCleaningPolicy />,
    },
    {
      key: "graph-pipeline",
      label: t("module.graph_pipeline"),
      children: <KnowledgeGraphPipeline />,
    },
    {
      key: "graph",
      label: t("module.knowledge_graph"),
      children: <GraphTemplateList />,
    },
    {
      key: "model",
      label: t("module.model_setting"),
      children: <KnowledgeModel activeTab={activeTab} />,
    },
    {
      key: "assistant",
      label: t("module.document_app"),
      children: <AssistantPage />,
    },
  ];

  return (
    <PageLayoutTabs
      header={{
        title: t("module.knowledge"),
        description: t("knowledge.desc"),
        icon: {
          src: '/images/space/knowledge-icon.png',
          bgColor: "shadow-blue-200/50",
          className: "size-full",
        },
      }}
      tabs={tabs}
      activeKey={activeTab}
      onTabChange={handleTabChange}
    />
  );
}

export default KnowledgePage;
